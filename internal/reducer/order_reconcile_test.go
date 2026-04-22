package reducer

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func reconcileTestState() state.State {
	return state.State{
		Orders: map[string]state.OrderNode{
			"run": {OrderID: "run", Status: state.OrderActive, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageCompleted),
				{StageIndex: 1, TaskKey: "quality", Status: state.StageRunning, Attempts: []state.AttemptNode{
					{AttemptID: "a1", SessionID: "s1", Status: state.AttemptRunning},
				}},
			}},
			"two": {OrderID: "two", Status: state.OrderActive, Stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "execute", Status: state.StageDispatching, Attempts: []state.AttemptNode{
					{AttemptID: "b1", Status: state.AttemptLaunching, Error: "earlier"},
				}},
				stageNode(1, "quality", "", state.StageReview),
			}},
			"rev": {OrderID: "rev", Status: state.OrderActive, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageReview),
			}},
			"failed": {OrderID: "failed", Status: state.OrderFailed, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageFailed),
			}},
			"delivery": {OrderID: "delivery", Status: state.OrderFailed, Delivery: &state.OrderDeliveryNode{Branch: "polaris/delivery"}, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageFailed),
			}},
		},
		PendingReviews: map[string]state.PendingReviewNode{
			"rev":    {OrderID: "rev", StageIndex: 0},
			"failed": {OrderID: "failed", StageIndex: 0},
		},
		LastEventID: "10",
	}
}

func TestStageResetReturnsRunningStageToPending(t *testing.T) {
	current := reconcileTestState()
	event := mustStateEvent(11, ingest.EventStageReset, map[string]any{
		"order_id": "run", "stage_index": 1, "reason": "restart cleared stale dispatch",
	}, fixtureTime())

	next, effects, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 {
		t.Fatalf("effects = %d, want 0", len(effects))
	}
	order := next.Orders["run"]
	if order.Status != state.OrderPending {
		t.Errorf("order status = %q, want pending", order.Status)
	}
	stage := order.Stages[1]
	if stage.Status != state.StagePending {
		t.Errorf("stage status = %q, want pending", stage.Status)
	}
	attempt := stage.Attempts[0]
	if attempt.Status != state.AttemptFailed {
		t.Errorf("attempt status = %q, want failed", attempt.Status)
	}
	if attempt.Error != "restart cleared stale dispatch" {
		t.Errorf("attempt error = %q", attempt.Error)
	}
	if !attempt.CompletedAt.Equal(fixtureTime()) {
		t.Errorf("attempt completed_at = %v, want %v", attempt.CompletedAt, fixtureTime())
	}
	if next.LastEventID != "11" {
		t.Errorf("LastEventID = %q, want 11", next.LastEventID)
	}
	if current.Orders["run"].Stages[1].Status != state.StageRunning {
		t.Fatal("stage_reset mutated its input state")
	}

	again, _, err := Reduce(next, mustStateEvent(12, ingest.EventStageReset, map[string]any{
		"order_id": "run", "stage_index": 1, "reason": "restart cleared stale dispatch",
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce again: %v", err)
	}
	if !reflect.DeepEqual(again, next) {
		t.Fatal("re-applied stage_reset changed state")
	}
}

func TestStageResetKeepsExistingErrorAndBusyOrder(t *testing.T) {
	current := reconcileTestState()
	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventStageReset, map[string]any{
		"order_id": "two", "stage_index": 0, "reason": "restart",
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	order := next.Orders["two"]
	if order.Stages[0].Status != state.StagePending {
		t.Errorf("stage status = %q, want pending", order.Stages[0].Status)
	}
	if got := order.Stages[0].Attempts[0]; got.Status != state.AttemptFailed || got.Error != "earlier" {
		t.Errorf("attempt = %+v, want failed with its earlier error", got)
	}
	if order.Status != state.OrderActive {
		t.Errorf("order status = %q, want active while a stage is in review", order.Status)
	}
}

func TestStageResetIgnoresNonBusyStages(t *testing.T) {
	tests := []struct {
		name       string
		orderID    string
		stageIndex int
	}{
		{name: "review stage", orderID: "rev", stageIndex: 0},
		{name: "completed stage", orderID: "run", stageIndex: 0},
		{name: "terminal order", orderID: "failed", stageIndex: 0},
		{name: "missing order", orderID: "nope", stageIndex: 0},
		{name: "stage out of range", orderID: "run", stageIndex: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current := reconcileTestState()
			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventStageReset, map[string]any{
				"order_id": tt.orderID, "stage_index": tt.stageIndex, "reason": "restart",
			}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if !reflect.DeepEqual(next, current) {
				t.Fatal("stage_reset changed state")
			}
		})
	}
}

func TestOrderArchivedDeletesTerminalOrder(t *testing.T) {
	current := reconcileTestState()
	next, effects, err := Reduce(current, mustStateEvent(11, ingest.EventOrderArchived, map[string]any{
		"order_id": "failed",
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 {
		t.Fatalf("effects = %d, want 0", len(effects))
	}
	if _, ok := next.Orders["failed"]; ok {
		t.Error("archived order still present")
	}
	if _, ok := next.PendingReviews["failed"]; ok {
		t.Error("archived order's pending review still present")
	}
	if next.LastEventID != "11" {
		t.Errorf("LastEventID = %q, want 11", next.LastEventID)
	}
	if _, ok := current.Orders["failed"]; !ok {
		t.Fatal("order_archived mutated its input state")
	}

	again, _, err := Reduce(next, mustStateEvent(12, ingest.EventOrderArchived, map[string]any{
		"order_id": "failed",
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce again: %v", err)
	}
	if !reflect.DeepEqual(again, next) {
		t.Fatal("re-applied order_archived changed state")
	}
}

func TestOrderArchivedKeepsLiveAndDeliveryOrders(t *testing.T) {
	for _, orderID := range []string{"run", "rev", "delivery", "missing"} {
		t.Run(orderID, func(t *testing.T) {
			current := reconcileTestState()
			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventOrderArchived, map[string]any{
				"order_id": orderID,
			}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if !reflect.DeepEqual(next, current) {
				t.Fatal("order_archived changed state")
			}
		})
	}
}

func TestSessionAdoptedTakesOverMergingStage(t *testing.T) {
	current := state.State{
		Orders: map[string]state.OrderNode{
			"o1": {OrderID: "o1", Status: state.OrderActive, Stages: []state.StageNode{{
				StageIndex: 0,
				Status:     state.StageMerging,
				Merge:      &state.MergeRecoveryNode{WorktreeName: "wt", Mode: "local"},
			}}},
		},
	}
	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventSessionAdopted, map[string]any{
		"order_id": "o1", "stage_index": 0, "attempt_id": "adopted-s1", "session_id": "s1",
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	stage := next.Orders["o1"].Stages[0]
	if stage.Status != state.StageRunning {
		t.Errorf("stage status = %q, want running", stage.Status)
	}
	if stage.Merge != nil {
		t.Errorf("merge = %+v, want nil", stage.Merge)
	}
	if current.Orders["o1"].Stages[0].Merge == nil {
		t.Fatal("session_adopted mutated its input state")
	}
}
