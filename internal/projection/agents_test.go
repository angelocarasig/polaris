package projection

import (
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

func TestProjectPassesDriverAndAgentsThrough(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	order := state.OrderNode{
		OrderID: "ALE-12",
		Status:  state.OrderActive,
		Stages:  []state.StageNode{{StageIndex: 0, TaskKey: "drive", Status: state.StagePending}},
		Driver:  &state.DriverNode{SessionID: "s-driver", Status: state.AgentRunning},
		Agents: []state.AgentNode{{
			ID: "tutor-1", Role: "teacher", Skill: "tutor", Model: "claude-opus-5-5", Effort: "medium",
			Status: state.AgentRunning, SessionID: "s-tutor", Worktree: "ale-12--tutor-1", Branch: "ale-12--tutor-1",
			BriefPath: "brief.md", Goal: "zoom", RequestedAt: at, StartedAt: at, LastActivity: at,
			Attempts: []state.AttemptNode{{AttemptID: "ALE-12-agent-tutor-1-0", SessionID: "s-tutor", Status: state.AttemptRunning, StartedAt: at}},
		}},
	}
	projected := mustProjectOrder(t, order)
	if !reflect.DeepEqual(projected.Driver, order.Driver) || !reflect.DeepEqual(projected.Agents, order.Agents) {
		t.Fatalf("projected driver %+v agents %+v, want them unchanged", projected.Driver, projected.Agents)
	}

	// The projection holds its own copy.
	projected.Agents[0].Attempts[0].SessionID = "changed"
	projected.Driver.SessionID = "changed"
	if order.Agents[0].Attempts[0].SessionID != "s-tutor" || order.Driver.SessionID != "s-driver" {
		t.Fatal("projection shares agent state with canonical state")
	}
}

func mustProjectOrder(t *testing.T, order state.OrderNode) OrderProjection {
	t.Helper()
	st := state.State{
		Orders:        map[string]state.OrderNode{order.OrderID: order},
		SchemaVersion: statever.Current,
		LastEventID:   "1",
	}
	return mustProject(t, st, mode.ModeState{}).SnapshotView.Orders[0]
}
