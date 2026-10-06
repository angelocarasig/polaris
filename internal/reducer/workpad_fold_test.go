package reducer

import (
	"testing"

	"github.com/angelocarasig/polaris/internal/state"
)

// TestWorkpadFoldsSupersededStages folds a stage that ended without a run
// of its own into the stage that re-ran it, as the issue page does, so the
// tracker comment shows one row per stage and says it was re-run.
func TestWorkpadFoldsSupersededStages(t *testing.T) {
	order := state.OrderNode{OrderID: "ALE-9", Stages: []state.StageNode{
		{TaskKey: "drive", Status: state.StageFailed, Attempts: []state.AttemptNode{{AttemptID: "a", Status: state.AttemptFailed, Error: "exit status 1"}}},
		{TaskKey: "drive", Status: state.StageRunning, Attempts: []state.AttemptNode{
			{AttemptID: "b", Status: state.AttemptFailed}, {AttemptID: "c", Status: state.AttemptRunning},
		}},
		{TaskKey: "land", Status: state.StagePending},
	}}
	pad := orderWorkpad(order)
	if len(pad.Stages) != 2 {
		t.Fatalf("workpad stages = %+v, want the failed drive folded into the one that re-ran it", pad.Stages)
	}
	if got := pad.Stages[0]; got.Name != "drive" || got.Status != string(state.StageRunning) || got.Note != "re-run; 2 earlier runs" {
		t.Fatalf("drive row = %+v, want running, re-run after 2 earlier runs", got)
	}
	if got := pad.Stages[1]; got.Name != "land" || got.Note != "" {
		t.Fatalf("land row = %+v", got)
	}
}
