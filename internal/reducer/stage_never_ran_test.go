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

// TestAdvancingAStageWhoseOnlyRunFailedSkipsIt covers a stage reset after a
// restart: its only attempt failed with "restart cleared stale dispatch"
// and the stage went back to pending. Advancing it completes no run, so the
// stage is skipped and the failed attempt keeps its failure.
func TestAdvancingAStageWhoseOnlyRunFailedSkipsIt(t *testing.T) {
	reset := stageNode(0, "verify-ios", "", state.StagePending)
	reset.Attempts = []state.AttemptNode{{
		AttemptID: "o-0-attempt-0", SessionID: "s1", Status: state.AttemptFailed, Error: "restart cleared stale dispatch",
	}}
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {OrderID: "o", Status: state.OrderActive, Stages: []state.StageNode{reset, stageNode(1, "test-proof", "", state.StagePending)}},
	}}

	next := reduceAll(t, current,
		mustStateEvent(1, ingest.EventStageCompleted, map[string]any{"order_id": "o", "stage_index": 0}, fixtureTime()),
	)
	stage := next.Orders["o"].Stages[0]
	if stage.Status != state.StageSkipped {
		t.Fatalf("stage status = %q, want skipped", stage.Status)
	}
	if got := stage.Attempts[0]; got.Status != state.AttemptFailed || got.Error != "restart cleared stale dispatch" {
		t.Fatalf("attempt = %+v, want it still failed with its error", got)
	}
}

// TestLateCompletionOfAnEarlierFailedAttemptIsIgnored covers a session that
// a restart gave up on, its attempt failed and the stage re-run, which then
// reports completion late. The stage belongs to the retry now: the stale
// result changes nothing.
func TestLateCompletionOfAnEarlierFailedAttemptIsIgnored(t *testing.T) {
	retried := stageNode(0, "verify-ios", "", state.StageRunning)
	retried.Attempts = []state.AttemptNode{
		{AttemptID: "o-0-attempt-0", SessionID: "s1", Status: state.AttemptFailed, Error: "restart cleared stale dispatch"},
		{AttemptID: "o-0-attempt-1", SessionID: "s2", Status: state.AttemptRunning},
	}
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {OrderID: "o", Status: state.OrderActive, Stages: []state.StageNode{retried, stageNode(1, "test-proof", "", state.StagePending)}},
	}}

	next, effects, err := Reduce(current, mustStateEvent(1, ingest.EventStageCompleted,
		map[string]any{"order_id": "o", "stage_index": 0, "attempt_id": "o-0-attempt-0", "session_id": "s1"}, fixtureTime()))
	if err != nil {
		t.Fatalf("Reduce: %v", err)
	}
	if len(effects) != 0 || !reflect.DeepEqual(next.Orders, current.Orders) {
		t.Fatalf("stale completion changed the order: stages %v", stageKeys(next.Orders["o"].Stages))
	}
}

// TestCompletingARetryKeepsTheEarlierFailure completes a stage on its
// second attempt; the first attempt's failure stays in its history.
func TestCompletingARetryKeepsTheEarlierFailure(t *testing.T) {
	retried := stageNode(0, "verify-ios", "", state.StageRunning)
	retried.Attempts = []state.AttemptNode{
		{AttemptID: "o-0-attempt-0", SessionID: "s1", Status: state.AttemptFailed, Error: "restart cleared stale dispatch"},
		{AttemptID: "o-0-attempt-1", SessionID: "s2", Status: state.AttemptRunning},
	}
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {OrderID: "o", Status: state.OrderActive, Stages: []state.StageNode{retried, stageNode(1, "test-proof", "", state.StagePending)}},
	}}

	next := reduceAll(t, current,
		mustStateEvent(1, ingest.EventStageCompleted, map[string]any{"order_id": "o", "stage_index": 0}, fixtureTime()),
	)
	stage := next.Orders["o"].Stages[0]
	if stage.Status != state.StageCompleted {
		t.Fatalf("stage status = %q, want completed", stage.Status)
	}
	if got := []state.AttemptStatus{stage.Attempts[0].Status, stage.Attempts[1].Status}; !reflect.DeepEqual(got, []state.AttemptStatus{state.AttemptFailed, state.AttemptCompleted}) {
		t.Fatalf("attempt statuses = %v, want failed then completed", got)
	}
}
