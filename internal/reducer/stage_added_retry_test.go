package reducer

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func reduceAll(t *testing.T, current state.State, events ...ingest.StateEvent) state.State {
	t.Helper()
	for _, event := range events {
		next, _, err := Reduce(current, event)
		if err != nil {
			t.Fatalf("reduce %s: %v", event.Type, err)
		}
		current = next
	}
	return current
}

// TestRetriedOrderKeepsDispatchedStageIndex replays ALE-9's events: a failed
// order gets an execute stage, the execute is dispatched, and a second
// stage_added arrives while it runs. The execute keeps its index, so its
// completion completes the execute and not the stage added after it.
func TestRetriedOrderKeepsDispatchedStageIndex(t *testing.T) {
	failed := state.State{Orders: map[string]state.OrderNode{
		"ALE-9": {OrderID: "ALE-9", Status: state.OrderFailed, Stages: []state.StageNode{
			stageNode(0, "execute", "", state.StageCompleted),
			stageNode(1, "verify-ios", "", state.StageFailed),
			stageNode(2, "test-proof", "", state.StagePending),
		}},
	}}
	at := fixtureTime()
	attempt := map[string]any{"order_id": "ALE-9", "stage_index": 2, "attempt_id": "ALE-9-2-attempt-0", "session_id": "s-fix"}

	next := reduceAll(t, failed,
		mustStateEvent(1, ingest.EventStageAdded, map[string]any{"order_id": "ALE-9", "stage": map[string]any{"task_key": "execute"}}, at),
		mustStateEvent(2, ingest.EventDispatchRequested, attempt, at),
		mustStateEvent(3, ingest.EventDispatchCompleted, attempt, at),
		mustStateEvent(4, ingest.EventStageAdded, map[string]any{"order_id": "ALE-9", "stage": map[string]any{"task_key": "verify-ios"}}, at),
	)
	if got, want := stageKeys(next.Orders["ALE-9"].Stages), []string{
		"execute:completed", "verify-ios:failed", "execute:running", "verify-ios:pending", "test-proof:pending",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages before completion = %v, want %v", got, want)
	}

	next = reduceAll(t, next, mustStateEvent(5, ingest.EventStageCompleted, attempt, at))
	order := next.Orders["ALE-9"]
	if got, want := stageKeys(order.Stages), []string{
		"execute:completed", "verify-ios:failed", "execute:completed", "verify-ios:pending", "test-proof:pending",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages after completion = %v, want %v", got, want)
	}
	if order.Status != state.OrderActive {
		t.Fatalf("order status = %q, want active", order.Status)
	}
}

// TestStageResultCreditsTheStageHoldingItsAttempt covers a stage that moved
// after dispatch: the result names the attempt, so the stage that holds it
// completes or fails, not the stage now at the dispatched index.
func TestStageResultCreditsTheStageHoldingItsAttempt(t *testing.T) {
	shifted := func() state.State {
		running := stageNode(3, "execute", "", state.StageRunning)
		running.Attempts = []state.AttemptNode{{AttemptID: "o-2-attempt-0", SessionID: "s1", Status: state.AttemptRunning}}
		return state.State{Orders: map[string]state.OrderNode{
			"o": {OrderID: "o", Status: state.OrderActive, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageCompleted),
				stageNode(1, "verify-ios", "", state.StageFailed),
				stageNode(2, "verify-ios", "", state.StagePending),
				running,
				stageNode(4, "test-proof", "", state.StagePending),
			}},
		}}
	}
	result := map[string]any{"order_id": "o", "stage_index": 2, "attempt_id": "o-2-attempt-0", "session_id": "s1"}

	tests := []struct {
		name      string
		eventType ingest.EventType
		want      []string
	}{
		{"completed", ingest.EventStageCompleted, []string{"execute:completed", "verify-ios:failed", "verify-ios:pending", "execute:completed", "test-proof:pending"}},
		{"failed", ingest.EventStageFailed, []string{"execute:completed", "verify-ios:failed", "verify-ios:pending", "execute:failed", "test-proof:pending"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := reduceAll(t, shifted(), mustStateEvent(1, tt.eventType, result, fixtureTime()))
			stages := next.Orders["o"].Stages
			if got := stageKeys(stages); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("stages = %v, want %v", got, tt.want)
			}
			if got := stages[3].Attempts[0].Status; got == state.AttemptRunning {
				t.Fatalf("credited stage attempt still running")
			}
		})
	}
}
