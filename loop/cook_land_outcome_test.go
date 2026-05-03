package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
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
	}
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
