package snapshot

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/tracker"
)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeRepoFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitFiles writes files into repo and commits them, returning HEAD.
func commitFiles(t *testing.T, repo string, files map[string]string) string {
	t.Helper()
	for rel, content := range files {
		writeRepoFile(t, filepath.Join(repo, filepath.FromSlash(rel)), content)
	}
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "-m", "change")
	return runGit(t, repo, "rev-parse", "HEAD")
}

// proofRepo is a temp git repo with a code commit, a docs-only commit on
// top, then another code commit.
type proofRepo struct {
	dir                  string
	code, docs, codeMore string
}

func newProofRepo(t *testing.T) proofRepo {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	r := proofRepo{dir: dir}
	r.code = commitFiles(t, dir, map[string]string{"main.go": "package main\n"})
	r.docs = commitFiles(t, dir, map[string]string{
		"README.md":                        "# docs\n",
		"docs/guide.MD":                    "guide\n",
		".polaris/brain/codebase/note.txt": "learned\n",
	})
	r.codeMore = commitFiles(t, dir, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	return r
}

func TestStaleCheckerIgnoresDocsAndBrainCommits(t *testing.T) {
	t.Parallel()
	r := newProofRepo(t)
	checker := &staleChecker{cache: map[staleKey]bool{}}

	cases := []struct {
		name     string
		from, to string
		want     bool
	}{
		{"same commit", r.code, r.code, false},
		{"docs and brain only", r.code, r.docs, false},
		{"code commit", r.docs, r.codeMore, true},
		{"code after docs", r.code, r.codeMore, true},
		{"no head yet", r.code, "", false},
		{"no proof sha", "", r.code, true},
		{"unknown commit", "0123456789abcdef0123456789abcdef01234567", r.code, true},
	}
	for _, tc := range cases {
		if got := checker.isStale(r.dir, proof.KindTests, tc.from, tc.to); got != tc.want {
			t.Errorf("%s: isStale = %v, want %v", tc.name, got, tc.want)
		}
	}
	// The unknown commit is not cached, so a later fetch can still resolve it.
	if _, ok := checker.cache[staleKey{r.dir, proof.KindTests, "0123456789abcdef0123456789abcdef01234567", r.code}]; ok {
		t.Error("failed comparison was cached")
	}
	if stale, ok := checker.cache[staleKey{r.dir, proof.KindTests, r.code, r.docs}]; !ok || stale {
		t.Errorf("docs comparison cache = %v/%v, want false/true", stale, ok)
	}
}

func TestStaleCheckerRejectsOptionSHAs(t *testing.T) {
	t.Parallel()
	r := newProofRepo(t)
	out := filepath.Join(t.TempDir(), "pwned")
	evil := "--output=" + out
	checker := &staleChecker{cache: map[staleKey]bool{}}

	cases := []struct{ name, from, to string }{
		{"proof sha", evil, r.code},
		{"head sha", r.code, evil},
		{"both", evil, evil},
		{"uppercase hex", strings.ToUpper(r.code), r.code},
		{"too short", r.code[:6], r.code},
	}
	for _, tc := range cases {
		if !checker.isStale(r.dir, proof.KindTests, tc.from, tc.to) {
			t.Errorf("%s: isStale = false, want true", tc.name)
		}
		if _, ok := checker.cache[staleKey{r.dir, proof.KindTests, tc.from, tc.to}]; ok {
			t.Errorf("%s: invalid sha result was cached", tc.name)
		}
	}
	// --end-of-options guards git even if validation is bypassed.
	if _, err := proof.CodeChanged(r.dir, proof.KindTests, evil, r.code); err == nil {
		t.Error("CodeChanged with an option sha succeeded, want an error")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("git wrote %s (stat err %v)", out, err)
	}
	if checker.isStale(r.dir, proof.KindTests, r.code[:7], r.docs) {
		t.Error("abbreviated sha before a docs-only commit reported stale")
	}
}

func TestStaleCheckerCountsCodeRenamedToMarkdown(t *testing.T) {
	t.Parallel()
	r := newProofRepo(t)
	runGit(t, r.dir, "mv", "main.go", "main.md")
	runGit(t, r.dir, "commit", "-q", "-m", "rename")
	renamed := runGit(t, r.dir, "rev-parse", "HEAD")

	checker := &staleChecker{cache: map[staleKey]bool{}}
	if !checker.isStale(r.dir, proof.KindTests, r.codeMore, renamed) {
		t.Error("renaming code to markdown left proof current")
	}
}

// TestStaleCheckerJudgesByKind applies the proof kind's rule and caches
// each kind's answer apart: a commit of only a test leaves a screenshot
// current and makes the test results stale.
func TestStaleCheckerJudgesByKind(t *testing.T) {
	t.Parallel()
	r := newProofRepo(t)
	test := commitFiles(t, r.dir, map[string]string{"main_test.go": "package main\n"})
	checker := &staleChecker{cache: map[staleKey]bool{}}
	if checker.isStale(r.dir, proof.KindScreenshot, r.codeMore, test) {
		t.Error("a test-only commit made a screenshot stale")
	}
	if !checker.isStale(r.dir, proof.KindTests, r.codeMore, test) {
		t.Error("a test-only commit left the test results current")
	}
	if checker.isStale(r.dir, proof.KindScreenshot, r.codeMore, test) {
		t.Error("the screenshot's cached answer took the test results'")
	}
}

func writeManifest(t *testing.T, runtimeDir, orderID string, items []proof.ProofItem) {
	t.Helper()
	data, err := json.Marshal(proof.Manifest{OrderID: orderID, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, filepath.Join(runtimeDir, "proof", orderID, proof.ManifestFile), string(data))
}

func TestLoadSnapshotBuildsDeliveryProof(t *testing.T) {
	t.Parallel()
	r := newProofRepo(t)
	runtimeDir := filepath.Join(r.dir, ".polaris", "state")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

	testsMeta := map[string]any{"passed": float64(12), "failed": float64(0), "coverage_pct": nil, "runner": "gotest"}
	writeManifest(t, runtimeDir, "POL 7", []proof.ProofItem{
		{ID: "p-video", Kind: proof.KindVideo, Title: "Demo", File: "p-video.mp4", SHA: r.code, Stage: "verify-ios"},
		{ID: "p-shot1", Kind: proof.KindScreenshot, Title: "Login", File: "p-shot1.png", SHA: r.code, Stage: "verify-ios"},
		{ID: "p-shot2", Kind: proof.KindScreenshot, Title: "Home", File: "p-shot2.png", SHA: r.code, Stage: "verify-ios"},
		{ID: "p-tests", Kind: proof.KindTests, Title: "Tests", File: "p-tests.json", SHA: r.code, Stage: "test-proof", Meta: testsMeta},
		{ID: "p-shot3", Kind: proof.KindScreenshot, Title: "Login", Caption: "after rework", File: "p-shot3.png", SHA: r.docs, Stage: "verify-ios"},
	})
	writeRepoFile(t, filepath.Join(runtimeDir, "mise.json"),
		`{"backlog":[{"id":"POL-7","title":"Add login","state":"in_review","url":"https://linear.app/x/POL-7"}]}`)

	loopState := loop.LoopState{
		Status: "running",
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{
				{
					ID:     "POL 7",
					Title:  "order title",
					Status: string(state.OrderInReview),
					Stages: []projection.StageProjection{{TaskKey: "execute", Status: "completed"}},
					Delivery: &state.OrderDeliveryNode{
						Branch:            "pol-7-add-login",
						HeadSHA:           r.docs,
						Tracker:           state.TrackerRef{Provider: "linear", Key: "POL-7"},
						LastExternalState: "in_progress",
					},
				},
			},
		},
	}

	snap, err := LoadSnapshot(runtimeDir, now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	d := snap.Orders[0].Delivery
	if d == nil {
		t.Fatal("delivery = nil")
	}
	if d.PR != nil {
		t.Errorf("pr = %+v, want nil before the PR opens", d.PR)
	}
	wantIssue := &IssueView{Key: "POL-7", Title: "Add login", State: "in_review", URL: "https://linear.app/x/POL-7", Provider: "linear"}
	if !reflect.DeepEqual(d.Issue, wantIssue) {
		t.Errorf("issue = %+v, want %+v", d.Issue, wantIssue)
	}

	type flags struct{ stale, superseded bool }
	want := map[string]flags{
		"p-video": {false, false},
		"p-shot1": {false, true},
		"p-shot2": {false, true},
		"p-tests": {false, false},
		"p-shot3": {false, false},
	}
	if len(d.Proof) != len(want) {
		t.Fatalf("proof count = %d, want %d", len(d.Proof), len(want))
	}
	for _, item := range d.Proof {
		if got := (flags{item.Stale, item.Superseded}); got != want[item.ID] {
			t.Errorf("%s: stale/superseded = %+v, want %+v", item.ID, got, want[item.ID])
		}
	}
	if got := d.Proof[0].URL; got != "/api/proof/POL%207/p-video.mp4" {
		t.Errorf("video url = %q", got)
	}
	if !reflect.DeepEqual(d.Proof[3].Meta, testsMeta) {
		t.Errorf("tests meta = %v, want %v", d.Proof[3].Meta, testsMeta)
	}
	if d.Proof[4].Caption != "after rework" {
		t.Errorf("caption = %q", d.Proof[4].Caption)
	}

	// A code commit on the order branch makes every item stale.
	loopState.Projection.Orders[0].Delivery.HeadSHA = r.codeMore
	snap, err = LoadSnapshot(runtimeDir, now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	for _, item := range snap.Orders[0].Delivery.Proof {
		if !item.Stale {
			t.Errorf("%s: stale = false after a code commit", item.ID)
		}
	}
}

// The header's "sent to tracker" state comes from the snapshot, so it
// survives a reload. It shows only while the order is still in the round
// the action was requested for.
func TestBuildDeliveryReviewAction(t *testing.T) {
	t.Parallel()
	runtimeDir := t.TempDir()
	cases := []struct {
		name   string
		status state.OrderLifecycleStatus
		round  int
		action state.ReviewActionRequest
		want   string
	}{
		{"requested this round", state.OrderInReview, 2, state.ReviewActionRequest{Action: state.ReviewActionApprove, Round: 2}, "approve"},
		{"requested in an earlier round", state.OrderInReview, 3, state.ReviewActionRequest{Action: state.ReviewActionRework, Round: 2}, ""},
		{"order left review", state.OrderLanding, 2, state.ReviewActionRequest{Action: state.ReviewActionApprove, Round: 2}, ""},
		{"nothing requested", state.OrderInReview, 0, state.ReviewActionRequest{}, ""},
	}
	for _, tc := range cases {
		order := projection.OrderProjection{
			ID:     "o-1",
			Status: string(tc.status),
			Delivery: &state.OrderDeliveryNode{
				ReviewRound:           tc.round,
				ReviewAction:          tc.action,
				LastPublishError:      "gh: HTTP 502",
				LastReviewActionError: "approve: linear: HTTP 500",
			},
		}
		view := buildDelivery(runtimeDir, order, nil, proofStale)
		if view.ReviewAction != tc.want {
			t.Errorf("%s: review_action = %q, want %q", tc.name, view.ReviewAction, tc.want)
		}
		wantErr := ""
		if tc.status == state.OrderInReview {
			wantErr = "approve: linear: HTTP 500"
		}
		if view.ReviewActionError != wantErr {
			t.Errorf("%s: review_action_error = %q, want %q", tc.name, view.ReviewActionError, wantErr)
		}
		if view.LastPublishError != "gh: HTTP 502" {
			t.Errorf("%s: last_publish_error = %q", tc.name, view.LastPublishError)
		}
	}
}

func TestIssueView(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		orderID string
		d       state.OrderDeliveryNode
		backlog map[string]tracker.Issue
		want    *IssueView
	}{
		{
			name:    "no tracker ref and no backlog entry",
			orderID: "o-1",
			want:    nil,
		},
		{
			name:    "backlog entry matched by order id",
			orderID: "12",
			backlog: map[string]tracker.Issue{"12": {Key: "12", Title: "Fix bug", State: tracker.IssueTodo}},
			want:    &IssueView{Key: "12", Title: "Fix bug", State: "todo"},
		},
		{
			name:    "backlog entry carries labels, blockers and priority; the tracker ref URL wins",
			orderID: "o-3",
			d:       state.OrderDeliveryNode{Tracker: state.TrackerRef{Key: "ENG-4", URL: "ref-url"}},
			backlog: map[string]tracker.Issue{"ENG-4": {
				Key: "ENG-4", Title: "Ship it", State: tracker.IssueInProgress, URL: "issue-url",
				Labels: []string{"polaris"}, BlockedBy: []string{"ENG-1"}, Priority: 1,
			}},
			want: &IssueView{
				Key: "ENG-4", Title: "Ship it", State: "in_progress", URL: "ref-url",
				Labels: []string{"polaris"}, BlockedBy: []string{"ENG-1"}, Priority: 1,
			},
		},
		{
			name:    "tracker ref without backlog entry",
			orderID: "o-2",
			d:       state.OrderDeliveryNode{Tracker: state.TrackerRef{Key: "ENG-3", URL: "u"}, LastExternalState: "merging"},
			want:    &IssueView{Key: "ENG-3", Title: "order title", State: "merging", URL: "u"},
		},
	}
	for _, tc := range cases {
		got := issueView(tc.orderID, "order title", &tc.d, tc.backlog)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: issue = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestLatestStageStarts(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	starts := latestStageStarts([]projection.StageProjection{
		{TaskKey: "verify-ios", StartedAt: t0},
		{TaskKey: "revise", StartedAt: t0.Add(time.Hour)},
		{TaskKey: "verify-ios", StartedAt: t0.Add(2 * time.Hour)},
		{TaskKey: "land"},
	})
	want := proof.StageStarts{"verify-ios": t0.Add(2 * time.Hour), "revise": t0.Add(time.Hour)}
	if !reflect.DeepEqual(starts, want) {
		t.Errorf("starts = %v, want %v", starts, want)
	}
}
