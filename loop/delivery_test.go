package loop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/tracker"
)

const (
	pubOrder  = "ENG-7"
	pubBranch = "eng-7-show-login-errors"
)

type deliveryHarness struct {
	effects *deliveryEffects
	gh      *fakeGitHub
	wt      *fakeWorktree
	layout  paths.Layout
}

func newDeliveryHarness(t *testing.T) *deliveryHarness {
	t.Helper()
	gh := newFakeGitHub()
	wt := &fakeWorktree{}
	layout := paths.New(t.TempDir())
	return &deliveryHarness{
		effects: &deliveryEffects{github: gh, worktree: wt, layout: layout, draftOnStart: true},
		gh:      gh,
		wt:      wt,
		layout:  layout,
	}
}

func (h *deliveryHarness) proofDir(t *testing.T) string {
	t.Helper()
	dir, err := h.layout.ProofState(pubOrder)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// addProof registers a proof item for the order, as `polaris proof add` does.
func (h *deliveryHarness) addProof(t *testing.T, kind proof.Kind, title, ext, content string, at time.Time) proof.ProofItem {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src"+ext)
	if err := os.WriteFile(src, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if kind == proof.KindTests {
		// A tests run is registered with its counts.
		meta = map[string]any{"passed": 3, "failed": 0}
	}
	item, err := proof.Add(proof.AddRequest{
		Dir: h.proofDir(t), OrderID: pubOrder, Source: src, Kind: kind, Title: title,
		Stage: "verify-ios", SHA: "abcdef1234567", Now: at, Meta: meta,
	})
	if err != nil {
		t.Fatalf("add proof: %v", err)
	}
	return item
}

func deliveryEffect(t *testing.T, kind reducer.EffectType, payload any) reducer.Effect {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return reducer.Effect{EffectID: "e1", Type: kind, Payload: raw}
}

func publishEffect(t *testing.T) reducer.Effect {
	return deliveryEffect(t, reducer.EffectPublishPR, reducer.PublishPRPayload{
		OrderID: pubOrder, Branch: pubBranch, Title: "Show login errors",
		Rationale: "Errors were swallowed.", TrackerKey: pubOrder, TrackerURL: "https://linear.app/acme/issue/ENG-7",
	})
}

// phonePNG is a PNG the size of a phone screenshot, 440 by 956 pixels.
func phonePNG(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 440, 956))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func openDraftEffect(t *testing.T) reducer.Effect {
	return deliveryEffect(t, reducer.EffectOpenDraftPR, reducer.OpenDraftPRPayload{
		OrderID: pubOrder, Branch: pubBranch, Title: "Show login errors", TrackerKey: pubOrder,
		Workpad: delivery.Workpad{OrderID: pubOrder},
	})
}

func mustComplete(t *testing.T, result EffectResult) string {
	t.Helper()
	if result.Status != reducer.EffectResultCompleted || result.Err != nil {
		t.Fatalf("result = %+v (err %v), want completed", result, result.Err)
	}
	return outcome(t, result)
}

func followUpPayload[T any](t *testing.T, result EffectResult, want ingest.EventType) T {
	t.Helper()
	if result.FollowUp == nil || result.FollowUp.Type != string(want) {
		t.Fatalf("follow-up = %+v, want %s", result.FollowUp, want)
	}
	var payload T
	if err := json.Unmarshal(result.FollowUp.Payload, &payload); err != nil {
		t.Fatalf("decode follow-up: %v", err)
	}
	return payload
}

func callIndex(calls []string, prefix string) int {
	return slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func TestOpenDraftPRIsIdempotent(t *testing.T) {
	h := newDeliveryHarness(t)
	ctx := context.Background()

	result := h.effects.openDraftPR(ctx, openDraftEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	opened := followUpPayload[reducer.PROpenedPayload](t, result, ingest.EventPROpened)
	if opened.OrderID != pubOrder || opened.PRNumber != 1 || !opened.Draft || opened.PRURL == "" {
		t.Fatalf("pr_opened = %+v", opened)
	}
	calls := h.gh.Calls()
	if push, create := callIndex(calls, "Push"), callIndex(calls, "CreatePR"); push < 0 || create < push {
		t.Fatalf("calls = %q, want Push before CreatePR", calls)
	}
	if want := "CreatePR[" + pubBranch + " ENG-7: Show login errors true]"; !slices.Contains(calls, want) {
		t.Fatalf("calls = %q, want %s", calls, want)
	}
	if body := h.gh.Body(1); !strings.HasPrefix(body, "Fixes ENG-7\n") || !strings.Contains(body, delivery.PRBodyMarker) {
		t.Fatalf("draft body = %q", body)
	}

	// A crash after creating the PR re-runs the effect: it finds the PR,
	// and still pushes the commit that planned it.
	pushes := len(slices.DeleteFunc(h.gh.Calls(), func(c string) bool { return !strings.HasPrefix(c, "Push[") }))
	result = h.effects.openDraftPR(ctx, openDraftEffect(t))
	if after := len(slices.DeleteFunc(h.gh.Calls(), func(c string) bool { return !strings.HasPrefix(c, "Push[") })); after != pushes+1 {
		t.Fatalf("pushes = %d, want %d: the existing-PR path must push", after, pushes+1)
	}
	if got := mustComplete(t, result); got != deliveryOutcomeExisting {
		t.Fatalf("second outcome = %q", got)
	}
	if again := followUpPayload[reducer.PROpenedPayload](t, result, ingest.EventPROpened); again.PRNumber != 1 {
		t.Fatalf("second pr_opened = %+v", again)
	}
	if h.gh.PRCount() != 1 {
		t.Fatalf("PRs = %d, want 1", h.gh.PRCount())
	}
}

func TestOpenDraftPRDisabled(t *testing.T) {
	h := newDeliveryHarness(t)
	h.effects.draftOnStart = false
	result := h.effects.openDraftPR(context.Background(), openDraftEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomeDraftOff || result.FollowUp != nil {
		t.Fatalf("outcome = %q, follow-up %+v", got, result.FollowUp)
	}
	if calls := h.gh.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %q, want none", calls)
	}
}

func TestPushBranchPushes(t *testing.T) {
	h := newDeliveryHarness(t)
	result := h.effects.pushBranch(context.Background(), deliveryEffect(t, reducer.EffectPushBranch,
		reducer.PushBranchPayload{OrderID: pubOrder, Branch: pubBranch}))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	if calls := h.gh.Calls(); !slices.Equal(calls, []string{"Push[" + pubBranch + "]"}) {
		t.Fatalf("calls = %q", calls)
	}

	h.gh.errs["Push"] = errors.New("rejected")
	if result := h.effects.pushBranch(context.Background(), deliveryEffect(t, reducer.EffectPushBranch,
		reducer.PushBranchPayload{OrderID: pubOrder, Branch: pubBranch})); result.Status != reducer.EffectResultFailed {
		t.Fatalf("failed push result = %+v, want failed", result)
	}
}

func TestPublishPRTwiceKeepsOnePRWithLatestBody(t *testing.T) {
	h := newDeliveryHarness(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	if mustComplete(t, h.effects.openDraftPR(ctx, openDraftEffect(t))) != deliveryOutcomeApplied {
		t.Fatal("draft PR not opened")
	}
	video := h.addProof(t, proof.KindVideo, "Login demo", ".mp4", "mp4", t0)
	shot := h.addProof(t, proof.KindScreenshot, "Error state", ".png", phonePNG(t), t0)

	result := h.effects.publishPR(ctx, publishEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	published := followUpPayload[reducer.PRPublishedPayload](t, result, ingest.EventPRPublished)
	if published.PRNumber != 1 || published.ProofLinks == nil {
		t.Fatalf("pr_published = %+v", published)
	}
	links := *published.ProofLinks
	if len(links) != 2 || links[0].Title != "Login demo" || links[1].Title != "Error state" ||
		!strings.HasPrefix(links[0].URL, "https://github.com/user-attachments/") {
		t.Fatalf("proof links = %+v", links)
	}
	pr, err := h.gh.ViewPR(ctx, 1)
	if err != nil || pr.Draft {
		t.Fatalf("PR = %+v, %v; want ready", pr, err)
	}
	body := h.gh.Body(1)
	for _, want := range []string{
		"## Summary\n\nErrors were swallowed.",
		"## Ticket\n\n- **Issue:** [ENG-7: Show login errors](https://linear.app/acme/issue/ENG-7)",
		"\nhttps://github.com/user-attachments/assets/fake-1\n",
		`<img src="https://github.com/user-attachments/assets/fake-2" alt="Error state on the branch" width="184" height="400">`,
		"https://github.com/" + fakeGitHubRepo + "/pull/1/commits/abcdef1234567",
		delivery.PRBodyMarker,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, video.File) || strings.Contains(body, shot.File) || strings.Contains(body, "Fixes ENG-7") {
		t.Fatalf("body references local files or has a footer:\n%s", body)
	}
	if callIndex(h.gh.Calls(), "EditPR[1 ") < 0 {
		t.Fatalf("calls = %q, want EditPR on PR #1", h.gh.Calls())
	}

	// New proof, then publish again: same PR, body reflects the manifest,
	// and media already uploaded are not uploaded again.
	h.addProof(t, proof.KindTests, "Unit tests", ".json", "{}", t0.Add(time.Minute))
	result = h.effects.publishPR(ctx, publishEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("second outcome = %q", got)
	}
	if h.gh.PRCount() != 1 {
		t.Fatalf("PRs = %d, want 1", h.gh.PRCount())
	}
	if body := h.gh.Body(1); !strings.Contains(body, "## Tests") || !strings.Contains(body, "<td>Unit tests</td>") ||
		!strings.Contains(body, "assets/fake-1\n") {
		t.Fatalf("second body lacks the new tests item or the first uploads:\n%s", body)
	}
	uploads := 0
	for _, call := range h.gh.Calls() {
		if strings.HasPrefix(call, "EditPR[1 ") && !strings.HasSuffix(call, " 0]") {
			uploads++
		}
	}
	if uploads != 1 {
		t.Fatalf("calls = %q, want the media uploaded once", h.gh.Calls())
	}
	if n := slices.Index(h.gh.Calls(), "MarkReady[1]"); n < 0 || slices.Index(h.gh.Calls()[n+1:], "MarkReady[1]") >= 0 {
		t.Fatalf("calls = %q, want exactly one MarkReady", h.gh.Calls())
	}
}

func TestPublishPRCreatesMissingPR(t *testing.T) {
	h := newDeliveryHarness(t)
	h.addProof(t, proof.KindScreenshot, "Error state", ".png", "png", time.Now())
	result := h.effects.publishPR(context.Background(), publishEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	published := followUpPayload[reducer.PRPublishedPayload](t, result, ingest.EventPRPublished)
	if published.PRNumber != 1 || published.PRURL == "" || published.ProofLinks == nil || len(*published.ProofLinks) != 1 {
		t.Fatalf("pr_published = %+v", published)
	}
	// Opened as a draft, so nobody reviews the staging body, and marked
	// ready once its body is written.
	calls := h.gh.Calls()
	created := slices.Index(calls, "CreatePR["+pubBranch+" ENG-7: Show login errors true]")
	ready := slices.Index(calls, "MarkReady[1]")
	if created < 0 || ready < created || callIndex(calls[created:ready], "EditPR[1 ") < 0 {
		t.Fatalf("calls = %q, want a draft created, its body written, then marked ready", calls)
	}
	if body := h.gh.Body(1); strings.Contains(body, "Polaris is publishing") {
		t.Fatalf("the staging body was left:\n%s", body)
	}
}

func TestPublishPRLeavesClosedPRAlone(t *testing.T) {
	h := newDeliveryHarness(t)
	ctx := context.Background()
	mustComplete(t, h.effects.openDraftPR(ctx, openDraftEffect(t)))
	h.gh.UpdatePR(1, func(pr *github.PRState) { pr.State = github.PRStatusClosed })

	result := h.effects.publishPR(ctx, publishEffect(t))
	if got := mustComplete(t, result); got != deliveryOutcomePRNotOpen || result.FollowUp != nil {
		t.Fatalf("outcome = %q, follow-up %+v", got, result.FollowUp)
	}
	if h.gh.PRCount() != 1 {
		t.Fatalf("PRs = %d, want no second PR", h.gh.PRCount())
	}
}

func TestPublishPRUsesProjectTemplate(t *testing.T) {
	h := newDeliveryHarness(t)
	tmpl := filepath.Join(filepath.Dir(h.layout.ProofFlows), delivery.PRBodyTemplateFile)
	if err := os.MkdirAll(filepath.Dir(tmpl), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, []byte("# Custom\n\n{{.Summary}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustComplete(t, h.effects.publishPR(context.Background(), publishEffect(t)))
	if body := h.gh.Body(1); !strings.HasPrefix(body, "# Custom\n\n## Summary") || !strings.Contains(body, delivery.PRBodyMarker) {
		t.Fatalf("body = %q, want the template layout with the marker", body)
	}
}

// TestPublishPRFitsALongQualityNote is ALE-10: a quality note listing
// every violation made a body GitHub refuses. The published body fits the
// limit, and the cut note says it was cut, without naming Polaris's own
// files or pages.
func TestPublishPRFitsALongQualityNote(t *testing.T) {
	h := newDeliveryHarness(t)
	note := "Findings: 412 minor.\n\n" + strings.Repeat("Sources/Reader/Zoom.swift:12: comment explains what, not why\n", 2000)
	h.addProof(t, proof.KindQuality, "Quality review", ".md", note, time.Now())
	mustComplete(t, h.effects.publishPR(context.Background(), publishEffect(t)))
	body := h.gh.Body(1)
	if len(body) > delivery.MaxPRBodyBytes {
		t.Fatalf("published body is %d bytes, want at most %d", len(body), delivery.MaxPRBodyBytes)
	}
	if !strings.Contains(body, "Findings: 412 minor.") || !strings.Contains(body, "were cut to fit GitHub's limit") ||
		strings.Contains(body, ".polaris") || strings.Contains(body, "localhost") {
		t.Fatalf("body does not show the cut note as it should:\n%s", body[len(body)-800:])
	}
}

// TestPublishPRUploadsInBatches uploads more media than gh takes in one
// command in batches of maxAttachments, each through the staging body, and
// the published body shows every upload and no local file.
func TestPublishPRUploadsInBatches(t *testing.T) {
	h := newDeliveryHarness(t)
	for i := range 60 {
		h.addProof(t, proof.KindScreenshot, fmt.Sprintf("Screen %d", i), ".png", "png", time.Now())
	}
	mustComplete(t, h.effects.publishPR(context.Background(), publishEffect(t)))
	var batches []string
	for _, call := range h.gh.Calls() {
		if strings.HasPrefix(call, "CreatePR[") || (strings.HasPrefix(call, "EditPR[1 ") && strings.Contains(call, stagingBodyFile)) {
			batches = append(batches, call)
		}
	}
	if len(batches) != 2 || !strings.HasSuffix(batches[1], " 10]") {
		t.Fatalf("upload calls = %q, want a batch of 50, then one of 10", batches)
	}
	body := h.gh.Body(1)
	if n := strings.Count(body, `<img src="https://github.com/user-attachments/assets/fake-`); n != 60 {
		t.Fatalf("body shows %d uploads, want all 60:\n%s", n, body)
	}
	if strings.Contains(body, ".png") {
		t.Fatalf("body references a local file:\n%s", body)
	}
}

// TestPublishPRBodyThatCannotFitFailsForGood: when the parts of the body
// that are never cut pass the limit on their own, publish_pr fails for
// good, saying why, rather than retrying a request GitHub always refuses.
func TestPublishPRBodyThatCannotFitFailsForGood(t *testing.T) {
	h := newDeliveryHarness(t)
	effect := deliveryEffect(t, reducer.EffectPublishPR, reducer.PublishPRPayload{
		OrderID: pubOrder, Branch: pubBranch, Title: "Show login errors",
		Rationale: strings.Repeat("A very long summary. ", 4000), TrackerKey: pubOrder,
	})
	result := h.effects.publishPR(context.Background(), effect)
	if result.Status != reducer.EffectResultFailed || !errors.Is(result.Err, errEffectFinal) || !errors.Is(result.Err, delivery.ErrPRBodyTooLong) {
		t.Fatalf("result = %+v (err %v), want a final failure for the body's length", result, result.Err)
	}
	if h.gh.PRCount() != 0 {
		t.Fatalf("PRs = %d, want none created", h.gh.PRCount())
	}
}

func TestPublishPRQuotesQualityReview(t *testing.T) {
	h := newDeliveryHarness(t)
	h.addProof(t, proof.KindQuality, "Quality review", ".md", "No blocking issues.", time.Now())
	mustComplete(t, h.effects.publishPR(context.Background(), publishEffect(t)))
	if body := h.gh.Body(1); !strings.Contains(body, "## Notes\n\n**Quality review**\n\nNo blocking issues.") {
		t.Fatalf("body lacks the quality review:\n%s", body)
	}
}

// The comment is the reviewer's own rework feedback from the review page,
// so the poller must read it back as feedback.
func TestCommentPRPostsReviewerFeedback(t *testing.T) {
	h := newDeliveryHarness(t)
	ctx := context.Background()
	mustComplete(t, h.effects.openDraftPR(ctx, openDraftEffect(t)))
	result := h.effects.commentPR(ctx, deliveryEffect(t, reducer.EffectGitHubPRComment,
		reducer.GitHubPRCommentPayload{OrderID: pubOrder, PRNumber: 1, Body: "  Please rebase\n", ReviewRound: 2}))
	mustComplete(t, result)
	posted := followUpPayload[reducer.ReviewCommentPostedPayload](t, result, ingest.EventReviewCommentPosted)
	if posted.OrderID != pubOrder || posted.ReviewRound != 2 {
		t.Fatalf("review_comment_posted = %+v, want order %s round 2", posted, pubOrder)
	}
	pr, err := h.gh.ViewPR(ctx, 1)
	if err != nil || len(pr.Comments) != 1 {
		t.Fatalf("PR = %+v, %v", pr, err)
	}
	if got := pr.Comments[0].Body; got != "Please rebase" {
		t.Fatalf("comment body = %q, want the reviewer's text unmarked", got)
	}
	if strings.Contains(pr.Comments[0].Body, polarisMarkerPrefix) {
		t.Fatalf("comment body %q carries a Polaris marker, so the poller would drop it", pr.Comments[0].Body)
	}
}

func TestClosePRToleratesClosedPR(t *testing.T) {
	h := newDeliveryHarness(t)
	ctx := context.Background()
	mustComplete(t, h.effects.openDraftPR(ctx, openDraftEffect(t)))
	effect := deliveryEffect(t, reducer.EffectGitHubClosePR, reducer.GitHubClosePRPayload{OrderID: pubOrder, PRNumber: 1})
	if got := mustComplete(t, h.effects.closePR(ctx, effect)); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}

	h.gh.errs["ClosePR"] = errors.New("already closed")
	if got := mustComplete(t, h.effects.closePR(ctx, effect)); got != deliveryOutcomeAlreadyClosed {
		t.Fatalf("second outcome = %q", got)
	}
	h.gh.UpdatePR(1, func(pr *github.PRState) { pr.State = github.PRStatusOpen })
	if result := h.effects.closePR(ctx, effect); result.Status != reducer.EffectResultFailed {
		t.Fatalf("close failing on an open PR = %+v, want failed", result)
	}
}

func TestDeleteBranchRemovesWorktreeBranchesAndCaches(t *testing.T) {
	h := newDeliveryHarness(t)
	h.wt.branches = map[string]bool{pubBranch: true}
	h.gh.SetRemoteHead(pubBranch, "abc")
	derived := filepath.Join(h.proofDir(t), proofDerivedDir)
	if err := os.MkdirAll(derived, 0o755); err != nil {
		t.Fatal(err)
	}
	item := h.addProof(t, proof.KindScreenshot, "Shot", ".png", "png", time.Now())
	effect := deliveryEffect(t, reducer.EffectDeleteBranch, reducer.DeleteBranchPayload{OrderID: pubOrder, Branch: pubBranch})

	for range 2 { // the second run finds everything already gone
		if got := mustComplete(t, h.effects.deleteBranch(context.Background(), effect)); got != deliveryOutcomeApplied {
			t.Fatalf("outcome = %q", got)
		}
	}
	name := orderWorktreeName(pubOrder)
	if !slices.Equal(h.wt.cleaned, []string{name, name}) || !h.wt.cleanupOpts[0].KeepBranch {
		t.Fatalf("cleaned = %q opts %+v, want the order worktree, keeping the branch for DeleteBranch", h.wt.cleaned, h.wt.cleanupOpts)
	}
	if h.wt.branches[pubBranch] || !slices.Contains(h.wt.deletedBranches, pubBranch) {
		t.Fatalf("local branch not deleted: %v", h.wt.deletedBranches)
	}
	if _, err := h.gh.RemoteHead(context.Background(), pubBranch); !errors.Is(err, github.ErrRemoteRefNotFound) {
		t.Fatalf("remote branch still exists: %v", err)
	}
	if _, err := os.Stat(derived); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("derived cache still exists: %v", err)
	}
	// Proof media is kept for the review history.
	if _, err := os.Stat(filepath.Join(h.proofDir(t), item.File)); err != nil {
		t.Fatalf("proof media removed: %v", err)
	}
}

func TestGitHubEffectsWithoutGitHubComplete(t *testing.T) {
	h := newDeliveryHarness(t)
	h.effects.github = nil
	ctx := context.Background()
	results := map[string]EffectResult{
		"open":    h.effects.openDraftPR(ctx, openDraftEffect(t)),
		"push":    h.effects.pushBranch(ctx, deliveryEffect(t, reducer.EffectPushBranch, reducer.PushBranchPayload{OrderID: pubOrder, Branch: pubBranch})),
		"publish": h.effects.publishPR(ctx, publishEffect(t)),
		"close":   h.effects.closePR(ctx, deliveryEffect(t, reducer.EffectGitHubClosePR, reducer.GitHubClosePRPayload{OrderID: pubOrder, PRNumber: 1})),
	}
	for name, result := range results {
		if got := mustComplete(t, result); got != deliveryOutcomeNoGitHub {
			t.Errorf("%s outcome = %q, want %q", name, got, deliveryOutcomeNoGitHub)
		}
	}
	// The reviewer's rework comment can't be dropped quietly: it fails, so
	// the rework never moves the issue without its feedback.
	comment := h.effects.commentPR(ctx, deliveryEffect(t, reducer.EffectGitHubPRComment, reducer.GitHubPRCommentPayload{OrderID: pubOrder, PRNumber: 1, Body: "x"}))
	if comment.Status != reducer.EffectResultFailed || comment.FollowUp != nil {
		t.Fatalf("no-GitHub comment = %+v, want a failure with no follow-up", comment)
	}
	// Publish still follows up, so the issue moves to In Review.
	if published := followUpPayload[reducer.PRPublishedPayload](t, results["publish"], ingest.EventPRPublished); published.PRNumber != 0 || published.OrderID != pubOrder {
		t.Fatalf("no-GitHub pr_published = %+v", published)
	}
	effect := deliveryEffect(t, reducer.EffectDeleteBranch, reducer.DeleteBranchPayload{OrderID: pubOrder, Branch: pubBranch})
	if got := mustComplete(t, h.effects.deleteBranch(ctx, effect)); got != deliveryOutcomeApplied {
		t.Fatalf("delete_branch outcome = %q", got)
	}
}

func TestPRTitle(t *testing.T) {
	cases := map[[3]string]string{
		{"ENG-7", "Show  login\nerrors", "o"}: "ENG-7: Show login errors",
		{"", "Fix parser", "o"}:               "Fix parser",
		{"", "", "polaris-3"}:                 "polaris-3",
	}
	for in, want := range cases {
		if got := prTitle(in[0], in[1], in[2]); got != want {
			t.Errorf("prTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// orderedTracker fails the test if the issue moves to In Review while the
// PR is still a draft.
type orderedTracker struct {
	scriptedTracker
	t  *testing.T
	gh *fakeGitHub
}

func (o *orderedTracker) Transition(ctx context.Context, ref tracker.Ref, to tracker.IssueState) error {
	if to == tracker.IssueInReview {
		pr, err := o.gh.ViewPR(ctx, 1)
		if err != nil || pr.Draft {
			o.t.Errorf("issue moved to in_review before the PR was ready: %+v, %v", pr, err)
		}
	}
	return o.scriptedTracker.Transition(ctx, ref, to)
}

// TestReviewEffectsPublishBeforeTrackerTransition runs the effects the
// reducer plans when an order reaches review, through the executor, and
// checks the issue only moves once the PR is ready.
func TestReviewEffectsPublishBeforeTrackerTransition(t *testing.T) {
	gh := newFakeGitHub()
	tr := &orderedTracker{t: t, gh: gh}
	l, _, complete := newReviewLoop(t, gh, tr)

	complete(0, "c1")
	order := l.canonical.Orders[pubOrder]
	if order.Delivery.PRNumber != 1 || !order.Delivery.PRDraft {
		t.Fatalf("delivery = %+v, want draft PR #1 after the first commit", *order.Delivery)
	}

	complete(1, "c2")
	order = l.canonical.Orders[pubOrder]
	if order.Status != state.OrderInReview || order.Delivery.PRDraft {
		t.Fatalf("order = %s, delivery %+v; want in_review with a ready PR", order.Status, *order.Delivery)
	}
	if !slices.Contains(tr.writes, "transition "+pubOrder+"/"+pubOrder+" in_review") {
		t.Fatalf("tracker writes = %q, want the in_review transition", tr.writes)
	}
	if h := gh.PRCount(); h != 1 {
		t.Fatalf("PRs = %d, want 1", h)
	}
}

// TestPermanentPublishFailureKeepsIssueOutOfReview fails every publish
// attempt: the issue never moves to In Review, and the order records the
// error.
func TestPermanentPublishFailureKeepsIssueOutOfReview(t *testing.T) {
	gh := newFakeGitHub()
	tr := &scriptedTracker{}
	l, clock, complete := newReviewLoop(t, gh, tr)
	complete(0, "c1")

	gh.errs["EditPR"] = errors.New("gh: HTTP 502")
	complete(1, "c2")
	for range effectMaxAttempts {
		clock.now = clock.now.Add(24 * time.Hour)
		runEffectsUntilIdle(t, l)
	}

	order := l.canonical.Orders[pubOrder]
	if order.Status != state.OrderInReview || !strings.Contains(order.Delivery.LastPublishError, "HTTP 502") {
		t.Fatalf("order = %s, delivery %+v; want in_review with last_publish_error", order.Status, *order.Delivery)
	}
	if slices.Contains(tr.writes, "transition "+pubOrder+"/"+pubOrder+" in_review") {
		t.Fatalf("tracker writes = %q, want no in_review transition", tr.writes)
	}

	// A later successful publish clears the error and moves the issue.
	delete(gh.errs, "EditPR")
	result := (&deliveryEffects{github: gh, worktree: l.deps.Worktree, layout: paths.New(l.projectDir)}).publishPR(context.Background(), publishEffect(t))
	if err := l.emitEventChecked(ingest.EventType(result.FollowUp.Type), result.FollowUp.Payload); err != nil {
		t.Fatalf("pr_published: %v", err)
	}
	runEffectsUntilIdle(t, l)
	if d := l.canonical.Orders[pubOrder].Delivery; d.LastPublishError != "" {
		t.Fatalf("last_publish_error = %q after a successful publish", d.LastPublishError)
	}
	if !slices.Contains(tr.writes, "transition "+pubOrder+"/"+pubOrder+" in_review") {
		t.Fatalf("tracker writes = %q, want the in_review transition after the retry", tr.writes)
	}
}

// TestReviewWithoutGitHubStillMovesIssue checks the no-GitHub publish
// follow-up still moves the issue to In Review.
func TestReviewWithoutGitHubStillMovesIssue(t *testing.T) {
	tr := &scriptedTracker{}
	l, _, complete := newReviewLoop(t, nil, tr)
	complete(0, "c1")
	complete(1, "c2")
	if order := l.canonical.Orders[pubOrder]; order.Status != state.OrderInReview {
		t.Fatalf("status = %s, want in_review", order.Status)
	}
	if !slices.Contains(tr.writes, "transition "+pubOrder+"/"+pubOrder+" in_review") {
		t.Fatalf("tracker writes = %q, want the in_review transition", tr.writes)
	}
}

// newReviewLoop returns an effect test loop with a tracked two-stage
// delivery order, and complete(stage, head), which completes a stage with a
// new head commit and runs the effects that follow. gh may be nil.
func newReviewLoop(t *testing.T, gh *fakeGitHub, tr tracker.Tracker) (*Loop, *fakeEffectClock, func(stage int, head string)) {
	t.Helper()
	l, clock := newEffectTestLoop(t)
	if gh != nil {
		l.deps.GitHub = gh
	}
	l.deps.Tracker = tr
	l.config.GitHub.DraftPROnStart = true
	l.effects = nil
	l.registerTrackerEffects()
	l.registerDeliveryEffects()

	ref := state.TrackerRef{Provider: trackerProviderLocal, ID: pubOrder, Key: pubOrder}
	l.canonical.Orders[pubOrder] = state.OrderNode{
		OrderID: pubOrder,
		Title:   "Show login errors",
		Status:  state.OrderActive,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "execute", Status: state.StageRunning, Attempts: []state.AttemptNode{{AttemptID: "a0", Status: state.AttemptRunning}}},
			{StageIndex: 1, TaskKey: "verify-ios", Status: state.StagePending},
		},
		Delivery: &state.OrderDeliveryNode{Branch: pubBranch, BaseSHA: "base", HeadSHA: "base", Tracker: ref},
	}
	complete := func(stage int, head string) {
		t.Helper()
		if stage > 0 {
			// The next stage starts, as dispatch would mark it.
			order := l.canonical.Orders[pubOrder]
			order.Stages[stage].Status = state.StageRunning
			order.Stages[stage].Attempts = []state.AttemptNode{{AttemptID: fmt.Sprintf("a%d", stage), Status: state.AttemptRunning}}
			l.canonical.Orders[pubOrder] = order
		}
		if err := l.emitEventChecked(ingest.EventStageCompleted, map[string]any{
			"order_id": pubOrder, "stage_index": stage, "head_sha": head,
		}); err != nil {
			t.Fatalf("stage_completed: %v", err)
		}
		runEffectsUntilIdle(t, l)
	}
	return l, clock, complete
}

// TestPushBranchToLocalBareRemote pushes through the real GitHub client to a
// bare remote in a temp dir; no GitHub is contacted.
func TestPushBranchToLocalBareRemote(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	clone := filepath.Join(root, "clone")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "--bare", "--initial-branch=main", origin)
	git(root, "clone", origin, clone)
	git(clone, "checkout", "-B", "main")
	git(clone, "commit", "--allow-empty", "-m", "init")
	git(clone, "push", "origin", "main")
	git(clone, "checkout", "-b", pubBranch)
	git(clone, "commit", "--allow-empty", "-m", "stage 1")

	d := &deliveryEffects{github: &github.Client{Dir: clone, Env: []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}}}
	effect := deliveryEffect(t, reducer.EffectPushBranch, reducer.PushBranchPayload{OrderID: pubOrder, Branch: pubBranch})
	if got := mustComplete(t, d.pushBranch(context.Background(), effect)); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	head := git(clone, "rev-parse", "HEAD")
	if remote := git(clone, "ls-remote", "origin", "refs/heads/"+pubBranch); !strings.HasPrefix(remote, head) {
		t.Fatalf("remote = %q, want %s", remote, head)
	}
}
