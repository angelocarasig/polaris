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

// TestProjectPassesSimulatorLeasesThrough copies the simulator pool into
// the snapshot view, and a lease change changes the projection's hash.
func TestProjectPassesSimulatorLeasesThrough(t *testing.T) {
	st := state.State{
		Orders:        map[string]state.OrderNode{},
		SchemaVersion: statever.Current,
		LastEventID:   "1",
		Simulators: state.SimulatorPool{Capacity: 2, Leases: []state.SimLease{
			{LeaseID: "sim-1", OrderID: "ALE-12", AgentID: "pilot-1", Name: "polaris-ALE-12-pilot-1", Status: state.SimHeld, UDID: "U1"},
		}},
	}
	bundle := mustProject(t, st, mode.ModeState{})
	if !reflect.DeepEqual(bundle.SnapshotView.Simulators, st.Simulators) {
		t.Fatalf("simulators = %+v, want %+v", bundle.SnapshotView.Simulators, st.Simulators)
	}
	bundle.SnapshotView.Simulators.Leases[0].UDID = "changed"
	if st.Simulators.Leases[0].UDID != "U1" {
		t.Fatal("projection shares the leases with canonical state")
	}

	changed := st.Clone()
	changed.Simulators.Leases[0].Status = state.SimCloning
	changed.Simulators.Leases[0].UDID = ""
	if mustProject(t, changed, mode.ModeState{}).Hash == bundle.Hash {
		t.Fatal("hash ignores the simulator leases")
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
