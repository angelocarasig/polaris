package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/worktree"
)

// githubEffectTimeout bounds one GitHub effect: its git push, gh calls and
// attachment uploads. The executor's context has no deadline of its own.
const githubEffectTimeout = 5 * time.Minute

// maxProofTextBytes caps how much of a docs or quality item's markdown the
// PR body quotes.
const maxProofTextBytes = 64 << 10

const (
	// prBodyFile is the rendered body's name inside the order's proof
	// directory. It sits beside the media, so the body references each
	// attachment by its bare name.
	prBodyFile = "pr-body.md"
	// proofDerivedDir holds caches computed from an order's proof.
	proofDerivedDir = "derived"
)

// Outcomes a GitHub effect completes with, in its result payload.
const (
	deliveryOutcomeApplied = "applied"
	// deliveryOutcomeNoGitHub means the project has no delivery remote, so
	// there is nothing to push or publish.
	deliveryOutcomeNoGitHub = "no_github"
	// deliveryOutcomeDraftOff means [github].draft_pr_on_start is false.
	deliveryOutcomeDraftOff = "draft_pr_disabled"
	// deliveryOutcomeExisting means the branch already had an open PR.
	deliveryOutcomeExisting = "existing_pr"
	// deliveryOutcomePRNotOpen means the branch's PR was closed or merged
	// outside Polaris. The poller reports it; publishing must not open a
	// second PR next to it.
	deliveryOutcomePRNotOpen = "pr_not_open"
	// deliveryOutcomeAlreadyClosed means the PR was closed already.
	deliveryOutcomeAlreadyClosed = "already_closed"
)

// deliveryEffects performs the GitHub-side effects of delivery orders. Its
// handlers run off the main goroutine and read only their effect's payload,
// the order's proof files and the immutable fields below.
type deliveryEffects struct {
	github       GitHub // nil when the project has no delivery remote
	worktree     WorktreeManager
	layout       paths.Layout
	draftOnStart bool
	base         string     // the branch PRs target; rebases fetch it
	fetchMu      sync.Mutex // rebases of different orders fetch in turn
}

// registerDeliveryEffects registers the GitHub effect handlers. They are
// registered even without a GitHub client, and then complete without doing
// anything, so effects queued behind them for the same order still run.
func (l *Loop) registerDeliveryEffects() {
	d := &deliveryEffects{
		github:       l.deps.GitHub,
		worktree:     l.deps.Worktree,
		layout:       paths.New(l.projectDir),
		draftOnStart: l.config.GitHub.DraftPROnStart,
		base:         l.config.GitHub.Base,
	}
	handlers := map[reducer.EffectType]EffectHandler{
		reducer.EffectOpenDraftPR:     d.openDraftPR,
		reducer.EffectPushBranch:      d.pushBranch,
		reducer.EffectPublishPR:       d.publishPR,
		reducer.EffectGitHubPRComment: d.commentPR,
		reducer.EffectGitHubClosePR:   d.closePR,
		reducer.EffectDeleteBranch:    d.deleteBranch,
		reducer.EffectRebaseOrder:     d.rebaseOrder,
	}
	for kind, handler := range handlers {
		if err := l.registerEffectHandler(kind, handler); err != nil {
			l.logger.Error("register delivery effect handler failed", "type", string(kind), "error", err)
		}
	}
}

// openDraftPR pushes the order branch and opens its draft PR. A branch that
// already has an open PR (from a crash after creating it) reuses it.
func (d *deliveryEffects) openDraftPR(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.OpenDraftPRPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	if !d.draftOnStart {
		return effectDone(deliveryOutcomeDraftOff, nil)
	}
	if d.github == nil {
		return effectDone(deliveryOutcomeNoGitHub, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()

	existing, found, err := d.github.PRForBranch(ctx, payload.Branch)
	if err != nil {
		return effectFailed(fmt.Errorf("find PR for %s: %w", payload.Branch, err))
	}
	if found && existing.State != github.PRStatusOpen {
		return effectDone(deliveryOutcomePRNotOpen, nil)
	}
	// Push even when the PR exists, so the commit that planned this effect
	// shows on it.
	if err := d.github.Push(ctx, payload.Branch); err != nil {
		return effectFailed(fmt.Errorf("push %s: %w", payload.Branch, err))
	}
	if found {
		return effectDone(deliveryOutcomeExisting, prOpenedEvent(payload.OrderID, existing.Number, existing.URL, existing.Draft))
	}
	bodyFile, err := d.writeBody(payload.OrderID, draftPRBody(payload))
	if err != nil {
		return effectFailed(err)
	}
	ref, err := d.github.CreatePR(ctx, github.CreatePRInput{
		Branch:   payload.Branch,
		Title:    prTitle(payload.TrackerKey, payload.Title, payload.OrderID),
		BodyFile: bodyFile,
		Draft:    true,
	})
	if err != nil {
		return effectFailed(fmt.Errorf("create draft PR for %s: %w", payload.Branch, err))
	}
	return effectDone(deliveryOutcomeApplied, prOpenedEvent(payload.OrderID, ref.Number, ref.URL, true))
}

// pushBranch pushes new stage commits, so the draft PR shows progress.
func (d *deliveryEffects) pushBranch(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.PushBranchPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	if d.github == nil {
		return effectDone(deliveryOutcomeNoGitHub, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()
	if err := d.github.Push(ctx, payload.Branch); err != nil {
		return effectFailed(fmt.Errorf("push %s: %w", payload.Branch, err))
	}
	return effectDone(deliveryOutcomeApplied, nil)
}

// publishPR pushes the branch, uploads the proof media, replaces the PR body
// with one rendered from the proof manifest and marks the PR ready. It opens
// the PR, as a draft until its body is written, when there is none yet.
// Running it again edits the same PR. Success, and the no-GitHub case,
// follow up with pr_published, which moves the issue to In Review; a failed
// publish never does.
func (d *deliveryEffects) publishPR(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.PublishPRPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	if d.github == nil {
		return effectDone(deliveryOutcomeNoGitHub, prPublishedEvent(payload.OrderID, 0, "", nil))
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()

	if err := d.github.Push(ctx, payload.Branch); err != nil {
		return effectFailed(fmt.Errorf("push %s: %w", payload.Branch, err))
	}
	p, err := d.readProofBody(payload)
	if err != nil {
		return effectFailed(err)
	}
	if err := d.checkBodyFits(payload, p); errors.Is(err, delivery.ErrPRBodyTooLong) {
		// GitHub would refuse it on every attempt.
		return effectFailedForGood(err)
	} else if err != nil {
		return effectFailed(err)
	}

	existing, found, err := d.github.PRForBranch(ctx, payload.Branch)
	if err != nil {
		return effectFailed(fmt.Errorf("find PR for %s: %w", payload.Branch, err))
	}
	if found && existing.State != github.PRStatusOpen {
		return effectDone(deliveryOutcomePRNotOpen, nil)
	}
	number, url, draft := existing.Number, existing.URL, existing.Draft
	urls, ref, err := d.uploadMedia(ctx, payload, p, number)
	if err != nil {
		return effectFailed(err)
	}
	if !found {
		number, url, draft = ref.Number, ref.URL, true
	}
	if result := d.publishBody(ctx, payload, p, number, urls); result.Status != "" {
		return result
	}
	if draft {
		if err := d.github.MarkReady(ctx, number); err != nil {
			return effectFailed(fmt.Errorf("mark PR #%d ready: %w", number, err))
		}
	}
	return effectDone(deliveryOutcomeApplied, prPublishedEvent(payload.OrderID, number, url, proofLinks(p.media, urls)))
}

// commentPR posts the reviewer's own comment from the Polaris review page.
// It carries no Polaris marker: it is reviewer feedback, which the poller
// and the revise skill must read like a comment made on GitHub.
func (d *deliveryEffects) commentPR(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.GitHubPRCommentPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	// Without GitHub the feedback can't reach the PR, so the rework must not
	// go ahead: failing releases the round for the reviewer.
	if d.github == nil {
		return effectFailed(fmt.Errorf("comment on PR #%d: no GitHub client", payload.PRNumber))
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()
	if err := d.github.CommentPR(ctx, payload.PRNumber, strings.TrimSpace(payload.Body)); err != nil {
		return effectFailed(fmt.Errorf("comment on PR #%d: %w", payload.PRNumber, err))
	}
	return effectDone(deliveryOutcomeApplied, followUpEvent(ingest.EventReviewCommentPosted, reducer.ReviewCommentPostedPayload{
		OrderID:     payload.OrderID,
		ReviewRound: payload.ReviewRound,
	}))
}

// closePR closes the order's PR. A PR that is no longer open counts as
// closed.
func (d *deliveryEffects) closePR(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.GitHubClosePRPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	if d.github == nil {
		return effectDone(deliveryOutcomeNoGitHub, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()
	closeErr := d.github.ClosePR(ctx, payload.PRNumber)
	if closeErr == nil {
		return effectDone(deliveryOutcomeApplied, nil)
	}
	if pr, err := d.github.ViewPR(ctx, payload.PRNumber); err == nil && pr.State != github.PRStatusOpen {
		return effectDone(deliveryOutcomeAlreadyClosed, nil)
	}
	return effectFailed(fmt.Errorf("close PR #%d: %w", payload.PRNumber, closeErr))
}

// deleteBranch removes a finished order's worktree, its local branch, its
// remote branch and its derived proof caches. Each step tolerates having
// been done already, so the effect can run again after a crash.
func (d *deliveryEffects) deleteBranch(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.DeleteBranchPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	branch := strings.TrimSpace(payload.Branch)
	if branch == "" {
		return effectFailed(errors.New("delete_branch payload has no branch"))
	}
	if d.worktree != nil {
		// Cleanup keeps the branch: it would guess the branch from the
		// worktree name. The order branch is deleted by name below.
		name := orderWorktreeName(payload.OrderID)
		if err := d.worktree.Cleanup(name, worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
			return effectFailed(fmt.Errorf("remove worktree %s: %w", name, err))
		}
		if err := d.worktree.DeleteBranch(branch); err != nil {
			return effectFailed(err)
		}
	}
	if d.github != nil {
		ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
		defer cancel()
		if err := d.github.DeleteRemoteBranch(ctx, branch); err != nil {
			return effectFailed(fmt.Errorf("delete remote branch %s: %w", branch, err))
		}
	}
	if dir, err := d.layout.ProofState(payload.OrderID); err == nil {
		if err := os.RemoveAll(filepath.Join(dir, proofDerivedDir)); err != nil {
			return effectFailed(fmt.Errorf("clear derived proof for %s: %w", payload.OrderID, err))
		}
	}
	return effectDone(deliveryOutcomeApplied, nil)
}

// writeBody writes a PR body into the order's proof directory and returns
// its path.
func (d *deliveryEffects) writeBody(orderID, markdown string) (string, error) {
	dir, err := d.layout.ProofState(orderID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create proof dir for %s: %w", orderID, err)
	}
	path := filepath.Join(dir, prBodyFile)
	if err := filex.WriteFileAtomic(path, []byte(markdown)); err != nil {
		return "", fmt.Errorf("write PR body for %s: %w", orderID, err)
	}
	return path, nil
}

// readProofText reads a docs or quality item's markdown, capped at
// maxProofTextBytes. The file name comes from an agent-written manifest, so
// only a plain name inside the proof directory is read.
func readProofText(dir, file string) (string, bool) {
	if file == "" || file != filepath.Base(file) || file == "." || file == ".." {
		return "", false
	}
	f, err := os.Open(filepath.Join(dir, file))
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProofTextBytes))
	if err != nil || len(data) == 0 {
		return "", false
	}
	return string(data), true
}

// readOptional returns a file's contents, or "" when it does not exist.
func readOptional(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// prTitle is "<KEY>: <issue title>", or the title alone for an order with no
// tracker issue.
func prTitle(key, title, orderID string) string {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = orderID
	}
	if key = strings.TrimSpace(key); key != "" {
		return key + ": " + title
	}
	return title
}

// draftPRBody is the draft PR's description until publish replaces it.
func draftPRBody(payload reducer.OpenDraftPRPayload) string {
	var b strings.Builder
	if key := strings.TrimSpace(payload.TrackerKey); key != "" {
		fmt.Fprintf(&b, "Fixes %s\n\n", key)
	}
	b.WriteString("Draft: Polaris is still working on this order. Proof is added when it is ready for review.\n\n")
	b.WriteString(delivery.RenderWorkpad(payload.Workpad))
	b.WriteString("\n\n" + delivery.PRBodyMarker + "\n")
	return b.String()
}

func prOpenedEvent(orderID string, number int, url string, draft bool) *ingest.StateEvent {
	return followUpEvent(ingest.EventPROpened, reducer.PROpenedPayload{
		OrderID:  orderID,
		PRNumber: number,
		PRURL:    url,
		Draft:    draft,
	})
}

func prPublishedEvent(orderID string, number int, url string, links *[]state.ProofLink) *ingest.StateEvent {
	return followUpEvent(ingest.EventPRPublished, reducer.PRPublishedPayload{
		OrderID:    orderID,
		PRNumber:   number,
		PRURL:      url,
		ProofLinks: links,
	})
}

func followUpEvent(eventType ingest.EventType, payload any) *ingest.StateEvent {
	// The payloads are plain structs of strings, numbers and slices, which
	// always marshal.
	data, _ := json.Marshal(payload)
	return &ingest.StateEvent{Type: string(eventType), Payload: data}
}

func decodeEffect(effect reducer.Effect, into any) error {
	if err := json.Unmarshal(effect.Payload, into); err != nil {
		return fmt.Errorf("decode %s payload: %w", effect.Type, err)
	}
	return nil
}

func effectDone(outcome string, followUp *ingest.StateEvent) EffectResult {
	payload, _ := json.Marshal(map[string]string{"outcome": outcome})
	return EffectResult{Status: reducer.EffectResultCompleted, Payload: payload, FollowUp: followUp}
}

func effectFailed(err error) EffectResult {
	return EffectResult{Status: reducer.EffectResultFailed, Err: err}
}

// errEffectFinal marks an effect failure another attempt cannot change.
var errEffectFinal = errors.New("cannot succeed on a retry")

// effectFailedForGood fails an effect without retrying it: err is a
// failure another attempt would meet again, such as a PR body over
// GitHub's limit. A failed publish_pr is then offered for retry in the
// review UI, as after its last attempt.
func effectFailedForGood(err error) EffectResult {
	return effectFailed(fmt.Errorf("%w (%w)", err, errEffectFinal))
}
