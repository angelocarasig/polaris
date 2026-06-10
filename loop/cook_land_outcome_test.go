package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// TestFailStagePassesLandOutcome checks that a failed land stage's last
// stage_message outcome reaches the reducer as land_outcome, so the order
// returns to review instead of failing.
func TestFailStagePassesLandOutcome(t *testing.T) {
	l, _, cook := landingLoop(t)
	if err := l.failStage(nil, cook, "cook exited with status failed"); err != nil {
		t.Fatalf("failStage: %v", err)
	}

	got := l.canonical.Orders["d1"]
	if got.Status != state.OrderInReview {
		t.Fatalf("status = %q, want in_review", got.Status)
	}
	if got.Delivery.LastLandError != "ci_failed" || got.Delivery.ReviewRound != 1 {
		t.Fatalf("delivery = %+v, want last_land_error ci_failed in round 1", *got.Delivery)
	}
}

// TestFailedLandStageIsNotAnOrderFailure checks that a land failure, which
// returns the order to review, keeps the shared order worktree and records no
// order failure.
func TestFailedLandStageIsNotAnOrderFailure(t *testing.T) {
	l, wt, cook := landingLoop(t)
	if err := l.failStage(nil, cook, "cook exited with status failed"); err != nil {
		t.Fatalf("failStage: %v", err)
	}

	if len(wt.cleaned) != 0 {
		t.Fatalf("cleaned worktrees = %#v, want the order worktree kept", wt.cleaned)
	}
	if l.lastLoopFailure != nil {
		t.Fatalf("loop failure = %+v, want none", *l.lastLoopFailure)
	}
	data, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read loop events: %v", err)
	}
	if strings.Contains(string(data), string(event.LoopEventOrderFailed)) {
		t.Fatalf("loop events carry %s:\n%s", event.LoopEventOrderFailed, data)
	}
}

// landingLoop returns a loop holding delivery order d1 in landing, with a
// running land stage whose session reported a ci_failed outcome, and the
// land stage's cook.
func landingLoop(t *testing.T) (*Loop, *fakeWorktree, *cookHandle) {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{{
		ID: "d1", Status: OrderStatusActive,
		Stages: []Stage{{TaskKey: "execute", Skill: "execute", Status: StageStatusActive}},
	}}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	order := l.canonical.Orders["d1"]
	order.Status = state.OrderLanding
	order.Delivery = &state.OrderDeliveryNode{Branch: "polaris/d1", BaseSHA: "base", HeadSHA: "head", PRNumber: 7}
	order.Stages = []state.StageNode{
		{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted},
		{StageIndex: 1, TaskKey: "land", Skill: "land", Kind: state.StageKindLand, Status: state.StageRunning,
			Attempts: []state.AttemptNode{{AttemptID: "land-1", SessionID: "land-session", Status: state.AttemptRunning}}},
	}
	l.canonical.Orders["d1"] = order

	writer, err := event.NewEventWriter(runtimeDir, "land-session")
	if err != nil {
		t.Fatalf("event writer: %v", err)
	}
	payload, err := json.Marshal(map[string]any{"message": "CI failed twice", "blocking": false, "outcome": "ci_failed"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := writer.Append(context.Background(), event.Event{Type: event.EventStageMessage, Payload: payload}); err != nil {
		t.Fatalf("append stage message: %v", err)
	}

	cook := &cookHandle{
		cookIdentity: cookIdentity{orderID: "d1", stageIndex: 1, stage: Stage{TaskKey: "land", Skill: "land"}},
		session:      &mockSession{id: "land-session", status: "failed", done: make(chan struct{})},
		worktreeName: "d1",
	}
	return l, wt, cook
}

// appendLandMessage appends a stage_message to the land session's events.
func appendLandMessage(t *testing.T, l *Loop, msg map[string]any) {
	t.Helper()
	writer, err := event.NewEventWriter(l.runtimeDir, "land-session")
	if err != nil {
		t.Fatalf("event writer: %v", err)
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := writer.Append(context.Background(), event.Event{Type: event.EventStageMessage, Payload: payload}); err != nil {
		t.Fatalf("append stage message: %v", err)
	}
}

// TestCompletedLandStageWithFailureOutcomeFails checks that a land session
// which completes normally but reports ci_failed fails its stage, because an
// agent session can't exit non-zero: the order goes back to review, keeps
// its worktree and records no order failure.
func TestCompletedLandStageWithFailureOutcomeFails(t *testing.T) {
	l, wt, cook := landingLoop(t)
	cook.session = &mockSession{id: "land-session", status: "completed", done: make(chan struct{})}
	if err := l.handleCompletion(context.Background(), cook, StageResultCompleted, "completed"); err != nil {
		t.Fatalf("handleCompletion: %v", err)
	}

	got := l.canonical.Orders["d1"]
	if got.Status != state.OrderInReview {
		t.Fatalf("status = %q, want in_review", got.Status)
	}
	if got.Delivery.LastLandError != "ci_failed" {
		t.Fatalf("last_land_error = %q, want ci_failed", got.Delivery.LastLandError)
	}
	if got.Stages[1].Status != state.StageFailed {
		t.Fatalf("land stage = %q, want failed", got.Stages[1].Status)
	}
	if len(wt.cleaned) != 0 {
		t.Fatalf("cleaned worktrees = %#v, want the order worktree kept", wt.cleaned)
	}
	data, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read loop events: %v", err)
	}
	if strings.Contains(string(data), string(event.LoopEventOrderFailed)) {
		t.Fatalf("loop events carry %s:\n%s", event.LoopEventOrderFailed, data)
	}
}

// TestCompletedLandStageOutcome checks that only an explicit merged
// completes a land stage, leaving the order landing until GitHub reports the
// PR merged. A land session that reported no outcome fails its stage and
// returns the order to review: it may have stopped before merging.
func TestCompletedLandStageOutcome(t *testing.T) {
	tests := []struct {
		name       string
		msg        map[string]any
		wantStatus state.OrderLifecycleStatus
		wantStage  state.StageLifecycleStatus
		wantError  string
	}{
		{
			name:       "merged",
			msg:        map[string]any{"message": "Squash-merged PR #7", "blocking": false, "outcome": "merged"},
			wantStatus: state.OrderLanding, wantStage: state.StageCompleted,
		},
		{
			name:       "no outcome",
			msg:        map[string]any{"message": "done", "blocking": false},
			wantStatus: state.OrderInReview, wantStage: state.StageFailed, wantError: "land: no outcome reported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, wt, cook := landingLoop(t)
			appendLandMessage(t, l, tt.msg)
			cook.session = &mockSession{id: "land-session", status: "completed", done: make(chan struct{})}
			if err := l.handleCompletion(context.Background(), cook, StageResultCompleted, "completed"); err != nil {
				t.Fatalf("handleCompletion: %v", err)
			}

			got := l.canonical.Orders["d1"]
			if got.Status != tt.wantStatus {
				t.Fatalf("status = %q, want %q", got.Status, tt.wantStatus)
			}
			if got.Stages[1].Status != tt.wantStage {
				t.Fatalf("land stage = %q, want %q", got.Stages[1].Status, tt.wantStage)
			}
			if got.Delivery.LastLandError != tt.wantError {
				t.Fatalf("last_land_error = %q, want %q", got.Delivery.LastLandError, tt.wantError)
			}
			if len(wt.cleaned) != 0 {
				t.Fatalf("cleaned worktrees = %#v, want the order worktree kept", wt.cleaned)
			}
		})
	}
}

// TestFailedLandStageCarriesHead checks that a failed land stage reports the
// order worktree's head, so a land that pushed a rebased head returns the
// order at that head.
func TestFailedLandStageCarriesHead(t *testing.T) {
	l, _, cook := landingLoop(t)
	if err := l.failStage(nil, cook, "cook exited with status failed"); err != nil {
		t.Fatalf("failStage: %v", err)
	}
	if got := l.canonical.Orders["d1"].Delivery.HeadSHA; got != "d1-sha-0" {
		t.Fatalf("head_sha = %q, want the worktree head d1-sha-0", got)
	}
}
