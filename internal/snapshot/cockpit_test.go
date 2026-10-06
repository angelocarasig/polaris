package snapshot

import (
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
)

// TestLoadSnapshotShowsAgentCriteriaAndResumes gives the issue page's
// roster each agent's success criteria and how often its session was
// resumed after ending without a report.
func TestLoadSnapshotShowsAgentCriteriaAndResumes(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	loopState := loop.LoopState{Projection: projection.SnapshotView{Orders: []projection.OrderProjection{{
		ID: "ALE-12", Status: string(state.OrderActive),
		Agents: []state.AgentNode{{
			ID: "student-1", Role: "student", Status: state.AgentRunning, SpawnedBy: "tutor-1",
			Criteria: []string{"pinch zooms to 4x", "no new asyncAfter"}, Resumes: 2,
		}},
	}}}}
	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.Orders[0].Agents[0]
	if !reflect.DeepEqual(got.Criteria, []string{"pinch zooms to 4x", "no new asyncAfter"}) || got.Resumes != 2 || got.SpawnedBy != "tutor-1" {
		t.Fatalf("agent = %+v, want its criteria, 2 resumes and its spawner", got)
	}
}

// TestLoadSnapshotMarksAStageWaitingForItsWriter tells a finished stage the
// loop holds for an order-branch writer apart from one still running.
func TestLoadSnapshotMarksAStageWaitingForItsWriter(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	loopState := loop.LoopState{
		Projection: projection.SnapshotView{Orders: []projection.OrderProjection{{
			ID: "ALE-12", Status: string(state.OrderActive),
			Stages: []projection.StageProjection{
				{TaskKey: "execute", Status: string(state.StageRunning)},
				{TaskKey: "docs", Status: string(state.StagePending)},
			},
		}}},
		HeldStages: []loop.HeldStage{{OrderID: "ALE-12", StageIndex: 0, WriterID: "student-1"}},
	}
	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatal(err)
	}
	stages := snap.Orders[0].Stages
	if stages[0].WaitingForWriter != "student-1" || stages[1].WaitingForWriter != "" {
		t.Fatalf("stages = %+v, want the first waiting for student-1", stages)
	}
}
