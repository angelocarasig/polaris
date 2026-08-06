package reducer

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// TestStageCompletedWithoutAttemptSkipsTheStage covers ALE-9's phantom
// stage: a stage_completed reached a stage that was never dispatched. It
// holds no attempt, so nothing ran and the stage is skipped, not done.
func TestStageCompletedWithoutAttemptSkipsTheStage(t *testing.T) {
	ran := stageNode(1, "verify-ios", "", state.StageRunning)
	ran.Attempts = []state.AttemptNode{{AttemptID: "o-1-attempt-0", SessionID: "s1", Status: state.AttemptRunning}}
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {OrderID: "o", Status: state.OrderActive, Stages: []state.StageNode{
			stageNode(0, "verify-ios", "", state.StagePending),
			ran,
			stageNode(2, "test-proof", "", state.StagePending),
		}},
	}}

	next := reduceAll(t, current,
		mustStateEvent(1, ingest.EventStageCompleted, map[string]any{"order_id": "o", "stage_index": 0}, fixtureTime()),
		mustStateEvent(2, ingest.EventStageCompleted, map[string]any{"order_id": "o", "stage_index": 1, "attempt_id": "o-1-attempt-0"}, fixtureTime()),
	)
	if got, want := stageKeys(next.Orders["o"].Stages), []string{
		"verify-ios:skipped", "verify-ios:completed", "test-proof:pending",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %v, want %v", got, want)
	}
}
