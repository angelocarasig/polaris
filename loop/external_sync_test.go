package loop

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
)

// pollTracker is a tracker whose issues tests change between polls. It
// counts Get calls and can fail them.
type pollTracker struct {
	fakeTracker
	mu     sync.Mutex
	issues map[string]tracker.Issue
	gets   int
	getErr error
}

func newPollTracker() *pollTracker {
	return &pollTracker{issues: map[string]tracker.Issue{}}
}

func (p *pollTracker) Get(_ context.Context, keys []string) ([]tracker.Issue, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gets++
	if p.getErr != nil {
		return nil, p.getErr
	}
	var out []tracker.Issue
	for _, key := range keys {
		if issue, ok := p.issues[key]; ok {
			out = append(out, issue)
		}
	}
	return out, nil
}

func (p *pollTracker) set(key string, s tracker.IssueState, changedAt time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.issues[key] = tracker.Issue{Key: key, ID: "uuid-" + key, State: s, StateChangedAt: changedAt}
}

func (p *pollTracker) getCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gets
}

type externalHarness struct {
	t   *testing.T
	l   *Loop
	tr  *pollTracker
	gh  *fakeGitHub
	wt  *fakeWorktree
	now time.Time
}

func newExternalHarness(t *testing.T, runMode state.RunMode) *externalHarness {
	t.Helper()
	projectDir := t.TempDir()
	ordersPath := filepath.Join(paths.New(projectDir).State, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	h := &externalHarness{
		t:   t,
		tr:  newPollTracker(),
		gh:  newFakeGitHub(),
		wt:  &fakeWorktree{},
		now: extReviewAt.Add(10 * time.Minute),
	}
	cfg := config.DefaultConfig()
	cfg.Mode = string(runMode)
	h.l = New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   h.wt,
		Tracker:    h.tr,
		GitHub:     h.gh,
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        func() time.Time { return h.now },
		Logger:     slog.New(slog.DiscardHandler),
		OrdersFile: ordersPath,
	})
	h.l.canonical = state.State{Orders: map[string]state.OrderNode{}, Mode: runMode}
	h.l.canonicalLoaded = true
	return h
}

// addOrder seeds a tracked delivery order with key id. A PR is opened on
// the fake GitHub when prNumber > 0.
func (h *externalHarness) addOrder(id string, status state.OrderLifecycleStatus, prNumber int) {
	h.t.Helper()
	stages := []state.StageNode{
		{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted},
		{StageIndex: 1, TaskKey: "test-proof", Skill: "test-proof", Kind: state.StageKindProof, Status: state.StageCompleted},
	}
	if status == state.OrderActive {
		stages[1].Status = state.StageRunning
		stages[1].Attempts = []state.AttemptNode{{
			AttemptID: "attempt-" + id, SessionID: "sess-" + id, Status: state.AttemptRunning, StartedAt: extReviewAt,
		}}
	}
	order := state.OrderNode{
		OrderID: id,
		Status:  status,
		Stages:  stages,
		Delivery: &state.OrderDeliveryNode{
			Branch:            "polaris/" + id,
			BaseSHA:           "base",
			HeadSHA:           "head-" + id,
			PRNumber:          prNumber,
			ReviewRequestedAt: extReviewAt,
			Tracker:           state.TrackerRef{Provider: trackerProviderLocal, ID: "uuid-" + id, Key: id},
		},
	}
	if prNumber > 0 {
		h.gh.mu.Lock()
		h.gh.prs[prNumber] = &github.PRState{Number: prNumber, State: github.PRStatusOpen, HeadRef: "polaris/" + id}
		h.gh.mu.Unlock()
	}
	h.l.canonical.Orders[id] = order
}

func (h *externalHarness) order(id string) state.OrderNode {
	return h.l.canonical.Orders[id]
}

// sync runs one synchronous poll and reports whether canonical state
// changed.
func (h *externalHarness) sync() bool {
	h.t.Helper()
	before := h.l.canonical.LastEventID
	if err := h.l.syncExternalNow(context.Background()); err != nil {
		h.t.Fatalf("syncExternalNow: %v", err)
	}
	if err := h.l.canonical.Validate(); err != nil {
		h.t.Fatalf("canonical state invalid after sync: %v", err)
	}
	return h.l.canonical.LastEventID != before
}

// syncIdle runs a poll that must change nothing.
func (h *externalHarness) syncIdle(why string) {
	h.t.Helper()
	if h.sync() {
		h.t.Fatalf("%s: a repeated observation changed canonical state", why)
	}
}

func (h *externalHarness) requireStatus(id string, want state.OrderLifecycleStatus) {
	h.t.Helper()
	if got := h.order(id).Status; got != want {
		h.t.Fatalf("order %s status = %q, want %q", id, got, want)
	}
}

func TestExternalSyncAppliesEachChangeOnce(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("A", state.OrderInReview, 1)
	h.tr.set("A", tracker.IssueInReview, extReviewAt.Add(time.Second))

	h.syncIdle("in review waits")
	h.requireStatus("A", state.OrderInReview)

	h.tr.set("A", tracker.IssueMerging, extReviewAt.Add(time.Minute))
	if !h.sync() {
		t.Fatal("merging applied nothing")
	}
	h.requireStatus("A", state.OrderLanding)
	if stages := h.order("A").Stages; stages[len(stages)-1].Kind != state.StageKindLand {
		t.Fatalf("stages = %+v, want a land stage last", stages)
	}
	h.syncIdle("approval")

	h.gh.UpdatePR(1, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = "merged"
	})
	if !h.sync() {
		t.Fatal("merge applied nothing")
	}
	h.requireStatus("A", state.OrderCompleted)
	h.syncIdle("merge")
	if got := h.l.external.currentTargets(); len(got) != 0 {
		t.Fatalf("targets after completion = %+v, want none", got)
	}
}

func TestExternalSyncReworkReadsFeedbackOnce(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("B", state.OrderInReview, 2)
	h.gh.UpdatePR(2, func(pr *github.PRState) {
		pr.Comments = []github.Comment{
			{Author: "me", Body: "old", CreatedAt: extBefore},
			{Author: "me", Body: "workpad <!-- polaris:workpad -->", CreatedAt: extAfter},
			{Author: "me", Body: "please rename it", CreatedAt: extReviewAt.Add(2 * time.Minute)},
		}
	})
	h.gh.mu.Lock()
	h.gh.lineComments[2] = []github.LineComment{{Author: "me", Body: "nil check", Path: "a.go", Line: 4, CreatedAt: extReviewAt.Add(time.Minute)}}
	h.gh.mu.Unlock()

	h.syncIdle("no tracker decision yet")
	h.tr.set("B", tracker.IssueRework, extBefore)
	h.syncIdle("a rework from an earlier round is stale")
	if calls := callsOf(h.gh, "LineComments"); calls != 0 {
		t.Fatalf("LineComments called %d times before a current rework", calls)
	}

	h.tr.set("B", tracker.IssueRework, extReviewAt.Add(3*time.Minute))
	if !h.sync() {
		t.Fatal("rework applied nothing")
	}
	h.requireStatus("B", state.OrderActive)
	order := h.order("B")
	if order.Delivery.ReviewRound != 1 {
		t.Fatalf("review round = %d, want 1", order.Delivery.ReviewRound)
	}
	revise := order.Stages[2]
	if revise.Kind != state.StageKindRevise || !strings.HasSuffix(revise.ExtraPrompt, "@me a.go:4: nil check; @me please rename it") {
		t.Fatalf("revise stage = %+v, want the filtered feedback", revise)
	}
	h.syncIdle("rework")
	if calls := callsOf(h.gh, "LineComments"); calls != 1 {
		t.Fatalf("LineComments called %d times, want 1", calls)
	}
}

// TestExternalSyncReworkWaitsForPRRead checks that a current Rework whose PR
// could not be read waits for a poll that reads the comments, instead of
// briefing revise that nobody commented.
func TestExternalSyncReworkWaitsForPRRead(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("K", state.OrderInReview, 11)
	h.gh.UpdatePR(11, func(pr *github.PRState) {
		pr.Comments = []github.Comment{{Author: "me", Body: "split this function", CreatedAt: extReviewAt.Add(time.Minute)}}
	})
	h.tr.set("K", tracker.IssueRework, extReviewAt.Add(2*time.Minute))

	h.gh.mu.Lock()
	h.gh.errs["ViewPR"] = errors.New("gh unavailable")
	h.gh.mu.Unlock()
	h.syncIdle("rework with an unreadable PR")
	h.requireStatus("K", state.OrderInReview)

	// A spent budget skips the PR read the same way.
	h.gh.mu.Lock()
	delete(h.gh.errs, "ViewPR")
	h.gh.mu.Unlock()
	h.l.external.budget = requestBudget{limit: 0, window: time.Hour}
	h.syncIdle("rework with no GitHub budget")
	h.requireStatus("K", state.OrderInReview)

	h.l.external.budget = requestBudget{limit: githubPollBudget, window: githubBudgetWindow}
	if !h.sync() {
		t.Fatal("rework applied nothing once the PR was readable")
	}
	h.requireStatus("K", state.OrderActive)
	if revise := h.order("K").Stages[2]; !strings.HasSuffix(revise.ExtraPrompt, "@me split this function") {
		t.Fatalf("revise prompt = %q, want the PR comment", revise.ExtraPrompt)
	}
}

func TestExternalSyncAutoModeApprovesWithoutTracker(t *testing.T) {
	h := newExternalHarness(t, state.RunModeAuto)
	h.addOrder("C", state.OrderInReview, 3)
	h.addOrder("D", state.OrderInReview, 4)
	d := h.order("D")
	d.Delivery.LastLandError = "ci_failed"
	h.l.canonical.Orders["D"] = d

	if !h.sync() {
		t.Fatal("auto mode approved nothing")
	}
	h.requireStatus("C", state.OrderLanding)
	h.requireStatus("D", state.OrderInReview)
	h.syncIdle("auto approval")
}

func TestExternalSyncPRClosedMidCookStopsSession(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("E", state.OrderActive, 5)
	h.addOrder("F", state.OrderActive, 0)
	sessions := map[string]*mockSession{}
	for _, id := range []string{"E", "F"} {
		sessions[id] = &mockSession{id: "sess-" + id, status: "running", done: make(chan struct{})}
		h.l.cooks.activeCooksByOrder[id] = &cookHandle{
			cookIdentity: cookIdentity{orderID: id, stageIndex: 1, stage: Stage{TaskKey: "test-proof", Status: StageStatusActive}},
			session:      sessions[id],
			worktreeName: "order-" + id,
		}
	}

	h.gh.UpdatePR(5, func(pr *github.PRState) { pr.State = github.PRStatusClosed })
	h.tr.set("F", tracker.IssueCancelled, extAfter)
	if !h.sync() {
		t.Fatal("close and cancel applied nothing")
	}
	for _, id := range []string{"E", "F"} {
		h.requireStatus(id, state.OrderCancelled)
		if got := sessions[id].Status(); got != "killed" {
			t.Fatalf("order %s session status = %q, want killed", id, got)
		}
		if _, ok := h.l.cooks.activeCooksByOrder[id]; ok {
			t.Fatalf("order %s cook still active", id)
		}
		if stage := h.order(id).Stages[1]; stage.Status != state.StageCancelled {
			t.Fatalf("order %s stage = %q, want cancelled", id, stage.Status)
		}
	}
	slices.Sort(h.wt.cleaned)
	if !slices.Equal(h.wt.cleaned, []string{"order-E", "order-F"}) {
		t.Fatalf("cleaned worktrees = %v, want both order worktrees", h.wt.cleaned)
	}
	h.syncIdle("cancellation")
}

// TestExternalSyncPRMergedMidLandStopsSession checks that a merge observed
// while the land session still runs stops that session before the order's
// cleanup removes the worktree under it, and that the session's late result
// is dropped.
func TestExternalSyncPRMergedMidLandStopsSession(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("L", state.OrderLanding, 12)
	l := h.order("L")
	l.Stages = append(l.Stages, state.StageNode{
		StageIndex: 2, TaskKey: "land", Skill: "land", Kind: state.StageKindLand, Status: state.StageRunning,
		Attempts: []state.AttemptNode{{AttemptID: "land-L", SessionID: "sess-L", Status: state.AttemptRunning, StartedAt: extReviewAt}},
	})
	h.l.canonical.Orders["L"] = l
	session := &mockSession{id: "sess-L", status: "running", done: make(chan struct{})}
	h.l.cooks.activeCooksByOrder["L"] = &cookHandle{
		cookIdentity: cookIdentity{orderID: "L", stageIndex: 2, stage: Stage{TaskKey: "land", Skill: "land", Status: StageStatusActive}},
		session:      session,
		worktreeName: "L",
	}

	h.gh.UpdatePR(12, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = "merged"
	})
	if !h.sync() {
		t.Fatal("merge applied nothing")
	}
	h.requireStatus("L", state.OrderCompleted)
	if got := session.Status(); got != "killed" {
		t.Fatalf("land session status = %q, want killed", got)
	}
	if _, ok := h.l.cooks.activeCooksByOrder["L"]; ok {
		t.Fatal("land cook still active after the merge")
	}
	if stage := h.order("L").Stages[2]; stage.Status != state.StageCompleted {
		t.Fatalf("land stage = %q, want completed", stage.Status)
	}

	// The killed session's result arrives later and changes nothing.
	before := h.l.canonical.LastEventID
	if err := h.l.applyStageResult(context.Background(), StageResult{OrderID: "L", SessionID: "sess-L", Status: StageResultCancelled}); err != nil {
		t.Fatalf("applyStageResult: %v", err)
	}
	if h.l.canonical.LastEventID != before {
		t.Fatal("the stopped session's result changed canonical state")
	}
	h.syncIdle("merge")
}

func TestExternalSyncDraftChangeKeepsHeadSHA(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("G", state.OrderActive, 6)
	g := h.order("G")
	g.Delivery.PRDraft = true
	h.l.canonical.Orders["G"] = g
	h.gh.UpdatePR(6, func(pr *github.PRState) { pr.HeadSHA = "remote-sha" })

	if !h.sync() {
		t.Fatal("draft change applied nothing")
	}
	delivery := h.order("G").Delivery
	if delivery.PRDraft || delivery.HeadSHA != "head-G" {
		t.Fatalf("delivery = %+v, want ready PR with the local head", *delivery)
	}
	h.syncIdle("draft change")
}

func TestExternalSyncSkipsTrackerWhileRateLimited(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("H", state.OrderInReview, 0)
	h.tr.getErr = tracker.ErrRateLimited{RetryAt: h.now.Add(time.Minute)}

	h.syncIdle("rate limited")
	h.syncIdle("still rate limited")
	if got := h.tr.getCount(); got != 1 {
		t.Fatalf("tracker Get calls = %d, want 1 while rate limited", got)
	}

	h.tr.getErr = nil
	h.tr.set("H", tracker.IssueMerging, extAfter)
	h.now = h.now.Add(2 * time.Minute)
	if !h.sync() {
		t.Fatal("approval after the rate limit applied nothing")
	}
	h.requireStatus("H", state.OrderLanding)
}

func TestExternalTargets(t *testing.T) {
	current := state.State{Orders: map[string]state.OrderNode{
		"b": {OrderID: "b", Status: state.OrderInReview, Delivery: &state.OrderDeliveryNode{PRNumber: 2, ReviewRequestedAt: extReviewAt}},
		"a": {OrderID: "a", Status: state.OrderActive, Delivery: &state.OrderDeliveryNode{
			Tracker: state.TrackerRef{Provider: trackerProviderLocal, Key: "a"},
		}},
		"other-tracker": {OrderID: "other-tracker", Status: state.OrderActive, Delivery: &state.OrderDeliveryNode{
			Tracker: state.TrackerRef{Provider: trackerProviderLinear, Key: "ENG-1"},
		}},
		"done":       {OrderID: "done", Status: state.OrderCompleted, Delivery: &state.OrderDeliveryNode{PRNumber: 3}},
		"no-deliver": {OrderID: "no-deliver", Status: state.OrderActive},
		"untracked":  {OrderID: "untracked", Status: state.OrderActive, Delivery: &state.OrderDeliveryNode{Branch: "x"}},
	}}
	got := externalTargets(current, trackerProviderLocal)
	want := []externalTarget{
		{OrderID: "a", TrackerKey: "a"},
		{OrderID: "b", PRNumber: 2, InReview: true, ReviewRequestedAt: extReviewAt},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("targets = %+v, want %+v", got, want)
	}
}

// TestExternalPollRotatesStartUnderBudget gives each poll a budget of one PR
// read: successive polls must read every order's PR in turn, not the first
// order's every time.
func TestExternalPollRotatesStartUnderBudget(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	for i, id := range []string{"L1", "L2", "L3"} {
		h.addOrder(id, state.OrderActive, 20+i)
	}
	targets := externalTargets(h.l.canonical, trackerProviderLocal)

	var read []int
	for range 4 {
		h.l.external.budget = requestBudget{limit: 1, window: time.Hour}
		for _, obs := range h.l.external.poll(context.Background(), targets).Observations {
			if obs.PR != nil {
				read = append(read, obs.PR.Number)
			}
		}
	}
	if want := []int{20, 21, 22, 20}; !slices.Equal(read, want) {
		t.Fatalf("PRs read per poll = %v, want %v", read, want)
	}
}

func TestRequestBudget(t *testing.T) {
	b := requestBudget{limit: 2, window: time.Hour}
	start := extReviewAt
	if !b.take(start) || !b.take(start.Add(time.Minute)) {
		t.Fatal("budget refused a request within its limit")
	}
	if b.take(start.Add(2 * time.Minute)) {
		t.Fatal("budget allowed a request over its limit")
	}
	if !b.take(start.Add(time.Hour)) {
		t.Fatal("budget did not reset after its window")
	}
}

// TestExternalSyncerDeliversObservations runs the polling goroutine and
// checks that its observations reach the main goroutine and wake it.
func TestExternalSyncerDeliversObservations(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("I", state.OrderInReview, 0)
	h.tr.set("I", tracker.IssueMerging, extAfter)
	h.l.external.interval = 5 * time.Millisecond
	h.l.publishExternalTargets()

	ctx, cancel := context.WithCancel(context.Background())
	wake := make(chan struct{}, 1)
	h.l.external.start(ctx, wake)
	select {
	case <-wake:
	case <-time.After(5 * time.Second):
		t.Fatal("poller never woke the loop")
	}
	if err := h.l.drainExternalObservations(); err != nil {
		t.Fatalf("drain: %v", err)
	}
	cancel()
	h.l.external.wait(5 * time.Second)
	select {
	case <-h.l.external.done:
	default:
		t.Fatal("poller goroutine still running after cancel")
	}
	h.requireStatus("I", state.OrderLanding)
}

// TestRunStartupPollCompletesPRMergedWhileStopped restarts the loop after a
// PR merged while Polaris was stopped: the startup poll completes the order
// before the first cycle.
func TestRunStartupPollCompletesPRMergedWhileStopped(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("J", state.OrderInReview, 9)
	if err := h.l.persistCanonicalCheckpoint(); err != nil {
		t.Fatalf("persist canonical: %v", err)
	}
	h.gh.UpdatePR(9, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = "merged"
	})

	// The first cycle may bootstrap a scheduler cook; it exits at once so
	// shutdown does not wait for it.
	rt := newMockRuntime()
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		done := make(chan struct{})
		close(done)
		return exitedSession{&mockSession{id: req.Name + "-id", status: "completed", done: done}}, nil
	}
	deps := h.l.deps
	deps.Runtimes = map[string]loopruntime.Runtime{"process": rt}
	restarted := New(h.l.projectDir, "polaris", h.l.config, deps)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Run returns after its startup work.
	if err := restarted.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := restarted.canonical.Orders["J"].Status; got != state.OrderCompleted {
		t.Fatalf("order J after restart = %q, want completed", got)
	}
}

// exitedSession is a session that has already exited. Terminating it changes
// nothing, so shutdown never writes to it while its watcher reads it.
type exitedSession struct{ *mockSession }

func (exitedSession) Terminate() error { return nil }
func (exitedSession) ForceKill() error { return nil }

func callsOf(gh *fakeGitHub, method string) int {
	n := 0
	for _, call := range gh.Calls() {
		if strings.HasPrefix(call, method+"[") {
			n++
		}
	}
	return n
}
