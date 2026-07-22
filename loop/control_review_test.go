package loop

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/tracker/local"
)

// localReviewHarness is a supervised loop on the local tracker, so review
// actions run the same path as a project without Linear: the transition
// writes tracker-local.json and the poller reads it back.
type localReviewHarness struct {
	t  *testing.T
	l  *Loop
	tr *local.Tracker
	gh *fakeGitHub
	// writes records each tracker transition runEffects applied, in order.
	writes []tracker.IssueState
}

// recordingTracker records the transitions it passes on that changed the
// issue's state. One that finds the issue there already converges and
// changes nothing, so it isn't a write.
type recordingTracker struct {
	tracker.Tracker
	writes *[]tracker.IssueState
}

func (r recordingTracker) Transition(ctx context.Context, ref tracker.Ref, to tracker.IssueState) error {
	before, err := r.Get(ctx, []string{ref.Key})
	if err != nil {
		return err
	}
	if err := r.Tracker.Transition(ctx, ref, to); err != nil {
		return err
	}
	if len(before) == 1 && before[0].State == to {
		return nil
	}
	*r.writes = append(*r.writes, to)
	return nil
}

func newLocalReviewHarness(t *testing.T) *localReviewHarness {
	t.Helper()
	projectDir := t.TempDir()
	layout := paths.New(projectDir)
	if err := os.MkdirAll(layout.State, 0o755); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	if err := os.WriteFile(layout.Todos, []byte("1. [ ] Show login errors\n2. [ ] Untracked fallback\n"), 0o644); err != nil {
		t.Fatalf("write todos: %v", err)
	}
	ordersPath := filepath.Join(layout.State, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	h := &localReviewHarness{t: t, tr: local.New(layout), gh: newFakeGitHub()}
	cfg := config.DefaultConfig()
	cfg.Mode = string(state.RunModeSupervised)
	h.l = New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    h.tr,
		GitHub:     h.gh,
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		Logger:     slog.New(slog.DiscardHandler),
		OrdersFile: ordersPath,
	})
	h.l.canonical = state.State{Orders: map[string]state.OrderNode{}, Mode: state.RunModeSupervised}
	h.l.canonicalLoaded = true
	return h
}

// addReview seeds order key in review, with PR prNumber open on the fake
// GitHub. Review was requested an hour ago, so a tracker change made now
// counts as the reviewer's answer.
func (h *localReviewHarness) addReview(key string, status state.OrderLifecycleStatus, prNumber int) {
	h.t.Helper()
	h.l.canonical.Orders[key] = state.OrderNode{
		OrderID: key,
		Status:  status,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted},
		},
		Delivery: &state.OrderDeliveryNode{
			Branch:            "polaris/" + key,
			BaseSHA:           "base",
			HeadSHA:           "head-" + key,
			PRNumber:          prNumber,
			ReviewRequestedAt: time.Now().Add(-time.Hour),
			Tracker:           state.TrackerRef{Provider: trackerProviderLocal, ID: key, Key: key},
		},
	}
	h.gh.mu.Lock()
	h.gh.prs[prNumber] = &github.PRState{Number: prNumber, State: github.PRStatusOpen, HeadRef: "polaris/" + key}
	h.gh.mu.Unlock()
}

func (h *localReviewHarness) act(action string, key, value, prompt string) error {
	h.t.Helper()
	return h.l.dispatchControlCommand(ControlCommand{Action: action, OrderID: key, Value: value, Prompt: prompt})
}

// runEffects runs the order's pending effects in ledger order, the way the
// executor would, and returns their types.
func (h *localReviewHarness) runEffects(key string) []reducer.EffectType {
	h.t.Helper()
	ctx := context.Background()
	d := &deliveryEffects{github: h.gh}
	handlers := map[reducer.EffectType]EffectHandler{
		reducer.EffectTrackerTransition: trackerTransitionHandler(recordingTracker{Tracker: h.tr, writes: &h.writes}, trackerProviderLocal),
		reducer.EffectGitHubPRComment:   d.commentPR,
		reducer.EffectGitHubClosePR:     d.closePR,
	}
	var ran []reducer.EffectType
	// Results go through applyEffectResult, so follow-up events apply and
	// can plan further effects, which the next pass runs.
	for progressed := true; progressed; {
		progressed = false
		for _, record := range h.l.effectLedger.All() {
			if record.Status != reducer.EffectLedgerPending || effectOrderID(record.Effect) != key {
				continue
			}
			handler, ok := handlers[record.Effect.Type]
			if !ok {
				continue
			}
			if err := h.l.effectLedger.MarkRunning(record.EffectID); err != nil {
				h.t.Fatalf("mark running: %v", err)
			}
			result := handler(ctx, record.Effect)
			result.EffectID = record.EffectID
			if result.Err != nil {
				h.t.Fatalf("effect %s: %v", record.EffectID, result.Err)
			}
			if err := h.l.applyEffectResult(result); err != nil {
				h.t.Fatalf("apply effect %s: %v", record.EffectID, err)
			}
			ran = append(ran, record.Effect.Type)
			progressed = true
		}
	}
	return ran
}

func (h *localReviewHarness) sync() {
	h.t.Helper()
	if err := h.l.syncExternalNow(context.Background()); err != nil {
		h.t.Fatalf("syncExternalNow: %v", err)
	}
}

func (h *localReviewHarness) issueState(key string) tracker.IssueState {
	h.t.Helper()
	issues, err := h.tr.Get(context.Background(), []string{key})
	if err != nil || len(issues) != 1 {
		h.t.Fatalf("get issue %s: %v %v", key, issues, err)
	}
	return issues[0].State
}

func TestReviewApproveLandsThroughLocalTracker(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderInReview, 7)

	if err := h.act("review-approve", "1", "0", ""); err != nil {
		t.Fatalf("review-approve: %v", err)
	}
	if _, ok := h.l.effectLedger.Get("approve:1:0:tracker_transition"); !ok {
		t.Fatal("approve planned no tracker transition under its round key")
	}
	// Queued, not applied: the order moves only when the poller sees it.
	if got := h.l.canonical.Orders["1"].Status; got != state.OrderInReview {
		t.Fatalf("status = %q right after approve, want in_review", got)
	}
	// Approving again in the same round is acknowledged and plans nothing.
	before := len(h.l.effectLedger.All())
	if err := h.act("review-approve", "1", "", ""); err != nil {
		t.Fatalf("repeat approve: %v", err)
	}
	if got := len(h.l.effectLedger.All()); got != before {
		t.Fatalf("repeat approve grew the ledger from %d to %d", before, got)
	}

	if ran := h.runEffects("1"); len(ran) != 1 || ran[0] != reducer.EffectTrackerTransition {
		t.Fatalf("effects run = %v, want one tracker transition", ran)
	}
	if got := h.issueState("1"); got != tracker.IssueMerging {
		t.Fatalf("issue state = %q, want merging", got)
	}

	h.sync()
	order := h.l.canonical.Orders["1"]
	if order.Status != state.OrderLanding {
		t.Fatalf("status = %q after the poll, want landing", order.Status)
	}
	if last := order.Stages[len(order.Stages)-1]; last.Kind != state.StageKindLand || last.Status != state.StagePending {
		t.Fatalf("last stage = %+v, want a pending land stage", last)
	}
}

func TestReviewReworkCommentsBeforeTransition(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderInReview, 7)

	if err := h.act("review-rework", "1", "", "  "); err == nil || !strings.Contains(err.Error(), "comment empty") {
		t.Fatalf("rework without a comment: err = %v", err)
	}
	if err := h.act("review-rework", "1", "", "Rename the flag"); err != nil {
		t.Fatalf("review-rework: %v", err)
	}
	ran := h.runEffects("1")
	if len(ran) != 2 || ran[0] != reducer.EffectGitHubPRComment || ran[1] != reducer.EffectTrackerTransition {
		t.Fatalf("effects run = %v, want the comment then the transition", ran)
	}
	pr, err := h.gh.ViewPR(context.Background(), 7)
	if err != nil || len(pr.Comments) != 1 || pr.Comments[0].Body != "Rename the flag" {
		t.Fatalf("PR comments = %+v (err %v)", pr.Comments, err)
	}
	if got := h.issueState("1"); got != tracker.IssueRework {
		t.Fatalf("issue state = %q, want rework", got)
	}

	h.sync()
	order := h.l.canonical.Orders["1"]
	if order.Status != state.OrderActive || order.Delivery.ReviewRound != 1 {
		t.Fatalf("order = %s round %d, want active round 1", order.Status, order.Delivery.ReviewRound)
	}
}

// A rework comment that fails for good never moves the issue to Rework, so
// revise is never told the reviewer said nothing; the round is released and
// the reviewer can try again.
func TestReviewReworkCommentFailureMovesNothing(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderInReview, 7)
	if err := h.act("review-rework", "1", "", "Rename the flag"); err != nil {
		t.Fatalf("review-rework: %v", err)
	}
	commentID := "rework:1:0:github_pr_comment"
	noGitHub := &deliveryEffects{}
	for attempt := 1; attempt <= effectMaxAttempts; attempt++ {
		record, ok := h.l.effectLedger.Get(commentID)
		if !ok || record.Status != reducer.EffectLedgerPending {
			t.Fatalf("attempt %d: comment record = %+v", attempt, record)
		}
		if err := h.l.effectLedger.MarkRunning(commentID); err != nil {
			t.Fatalf("mark running: %v", err)
		}
		result := noGitHub.commentPR(context.Background(), record.Effect)
		result.EffectID = commentID
		if err := h.l.applyEffectResult(result); err != nil {
			t.Fatalf("apply failure: %v", err)
		}
	}

	if record, _ := h.l.effectLedger.Get(commentID); record.Status != reducer.EffectLedgerFailed {
		t.Fatalf("comment status = %s, want failed for good", record.Status)
	}
	for _, record := range h.l.effectLedger.All() {
		if record.Effect.Type == reducer.EffectTrackerTransition {
			t.Fatalf("planned %s after the comment failed", record.EffectID)
		}
	}
	if got := h.issueState("1"); got == tracker.IssueRework {
		t.Fatal("issue moved to rework without the comment")
	}
	d := h.l.canonical.Orders["1"].Delivery
	if d.ActionRequestedFor(0) || !strings.HasPrefix(d.LastReviewActionError, "rework: comment on PR #7") {
		t.Fatalf("delivery = %+v, want the round released with the error", d)
	}
	// The reviewer can send it again.
	if err := h.act("review-rework", "1", "", "Rename the flag"); err != nil {
		t.Fatalf("retry rework: %v", err)
	}
	if _, ok := h.l.effectLedger.Get("rework:1:0:retry1:github_pr_comment"); !ok {
		t.Fatal("retry planned no fresh comment")
	}
}

func TestReviewCloseCancelsIssueAndClosesPR(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderInReview, 7)

	if err := h.act("review-close", "1", "", ""); err != nil {
		t.Fatalf("review-close: %v", err)
	}
	ran := h.runEffects("1")
	if len(ran) != 2 || ran[0] != reducer.EffectTrackerTransition || ran[1] != reducer.EffectGitHubClosePR {
		t.Fatalf("effects run = %v, want the transition then the PR close", ran)
	}
	h.sync()
	if got := h.l.canonical.Orders["1"].Status; got != state.OrderCancelled {
		t.Fatalf("status = %q, want cancelled", got)
	}
}

// TestReviewCloseNeverReopensIssue replays gate 53's order 4, where the
// tracker went cancelled, in_review, cancelled: the reviewer closed the
// order while its publish ran, and the publish's pr_published planned In
// Review behind the close's Cancelled. Whether pr_published lands before the
// close or after it, no In Review is written after Cancelled.
func TestReviewCloseNeverReopensIssue(t *testing.T) {
	published := func(h *localReviewHarness) {
		h.t.Helper()
		if _, err := h.l.emitOrderEventApplied(ingest.EventPRPublished, reducer.PRPublishedPayload{OrderID: "1", PRNumber: 7}); err != nil {
			h.t.Fatalf("pr_published: %v", err)
		}
	}
	closed := func(h *localReviewHarness) {
		h.t.Helper()
		if err := h.act("review-close", "1", "", ""); err != nil {
			h.t.Fatalf("review-close: %v", err)
		}
	}
	tests := []struct {
		name  string
		steps []func(*localReviewHarness)
		want  []tracker.IssueState
	}{
		{
			name:  "publish reports after the close",
			steps: []func(*localReviewHarness){closed, published},
			want:  []tracker.IssueState{tracker.IssueCancelled},
		},
		{
			name:  "in_review queued before the close",
			steps: []func(*localReviewHarness){published, closed},
			want:  []tracker.IssueState{tracker.IssueInReview, tracker.IssueCancelled},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLocalReviewHarness(t)
			h.addReview("1", state.OrderInReview, 7)
			for _, step := range tt.steps {
				step(h)
			}
			h.runEffects("1")
			// The poller sees the closed PR and cancels the order, whose own
			// Cancelled finds the issue there already.
			h.sync()
			if got := h.l.canonical.Orders["1"].Status; got != state.OrderCancelled {
				t.Fatalf("status = %q, want cancelled", got)
			}
			h.runEffects("1")

			if !slices.Equal(h.writes, tt.want) {
				t.Fatalf("tracker writes = %v, want %v", h.writes, tt.want)
			}
			if got := h.issueState("1"); got != tracker.IssueCancelled {
				t.Fatalf("issue state = %q, want cancelled", got)
			}
		})
	}
}

func TestReviewActionRejected(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderActive, 7)
	h.addReview("2", state.OrderInReview, 8)
	untracked := h.l.canonical.Orders["2"]
	untracked.Delivery.Tracker = state.TrackerRef{}
	untracked.Delivery.ReviewRound = 3
	h.l.canonical.Orders["2"] = untracked

	tests := []struct {
		name, action, key, value, prompt, want string
	}{
		{"not in review", "review-approve", "1", "", "", "not in review"},
		{"missing order", "review-close", "nope", "", "", "not found"},
		{"stale round", "review-approve", "2", "2", "", "no longer current"},
		{"unreadable round", "review-approve", "2", "two", "", "unreadable"},
		{"approve without a tracker issue", "review-approve", "2", "", "", "no tracker issue"},
		{"rework without a tracker issue", "review-rework", "2", "", "fix", "no tracker issue"},
		{"retry without a failed publish", "retry-publish", "2", "", "", "no failed publish"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(h.l.effectLedger.All())
			err := h.act(tt.action, tt.key, tt.value, tt.prompt)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if got := len(h.l.effectLedger.All()); got != before {
				t.Fatalf("rejected action planned %d effects", got-before)
			}
		})
	}

	// Close still works without a tracker issue: it closes the PR.
	if err := h.act("review-close", "2", "3", ""); err != nil {
		t.Fatalf("review-close: %v", err)
	}
	// Another action in the same round is refused.
	if err := h.act("review-rework", "2", "", "fix"); err == nil || !strings.Contains(err.Error(), "already has close requested") {
		t.Fatalf("second action err = %v", err)
	}
}

func TestRetryPublishReplansPublish(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderInReview, 7)
	order := h.l.canonical.Orders["1"]
	order.Delivery.LastPublishError = "gh: HTTP 502"
	h.l.canonical.Orders["1"] = order

	if err := h.act("retry-publish", "1", "", ""); err != nil {
		t.Fatalf("retry-publish: %v", err)
	}
	found := false
	for _, record := range h.l.effectLedger.All() {
		if record.Effect.Type == reducer.EffectPublishPR && record.Status == reducer.EffectLedgerPending {
			found = true
		}
	}
	if !found {
		t.Fatal("retry-publish planned no publish_pr")
	}
	if got := h.l.canonical.Orders["1"].Delivery.LastPublishError; got != "" {
		t.Fatalf("last_publish_error = %q, want cleared", got)
	}
}

func TestControlSkipStopsLiveCook(t *testing.T) {
	h := newLocalReviewHarness(t)
	h.addReview("1", state.OrderActive, 7)
	order := h.l.canonical.Orders["1"]
	order.Stages = append(order.Stages, state.StageNode{
		StageIndex: 1, TaskKey: "test-proof", Skill: "test-proof", Status: state.StageRunning,
		Attempts: []state.AttemptNode{{AttemptID: "attempt-1", SessionID: "sess-1", Status: state.AttemptRunning}},
	})
	h.l.canonical.Orders["1"] = order
	session := &mockSession{id: "sess-1", status: "running", done: make(chan struct{})}
	h.l.cooks.activeCooksByOrder["1"] = &cookHandle{
		cookIdentity: cookIdentity{orderID: "1", stageIndex: 1, stage: Stage{TaskKey: "test-proof", Status: StageStatusActive}},
		session:      session,
		worktreeName: "order-1",
	}

	if err := h.act("skip", "1", "", ""); err != nil {
		t.Fatalf("skip: %v", err)
	}
	if got := h.l.canonical.Orders["1"].Status; got != state.OrderCancelled {
		t.Fatalf("status = %q, want cancelled", got)
	}
	if got := session.Status(); got != "killed" {
		t.Fatalf("session status = %q, want killed", got)
	}
	if _, ok := h.l.cooks.activeCooksByOrder["1"]; ok {
		t.Fatal("cook still active after cancel")
	}
}
