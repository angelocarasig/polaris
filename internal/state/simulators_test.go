package state

import (
	"strings"
	"testing"
)

// leaseState is agentState with two simulators: agent "a" holds one, and
// the second is being cloned for the running "drive" stage.
func leaseState() State {
	s := agentState()
	s.Simulators = SimulatorPool{Capacity: 2, Project: "abcd1234", Leases: []SimLease{
		{LeaseID: "sim-1", OrderID: "o", AgentID: "a", Project: "abcd1234", Name: "polaris-abcd1234-o-a", Status: SimHeld, UDID: "U1"},
		{LeaseID: "sim-2", OrderID: "o", TaskKey: "drive", Project: "abcd1234", Name: "polaris-abcd1234-o-drive", Status: SimCloning},
	}}
	return s
}

// TestSimCloneNameIdentifiesTheProject names a clone after the project, so
// two projects with the same order and holder never share a name, and
// gives the prefix that matches only that project's clones.
func TestSimCloneNameIdentifiesTheProject(t *testing.T) {
	one, other := SimProjectTag("/Users/me/one"), SimProjectTag("/Users/me/other")
	if len(one) != 8 || one == other || SimProjectTag("/Users/me/one") != one {
		t.Fatalf("tags %q and %q: want 8 stable, distinct characters", one, other)
	}
	name := SimCloneName(one, "ALE-12", "pilot-1")
	if name != "polaris-"+one+"-ALE-12-pilot-1" || !strings.HasPrefix(name, SimProjectPrefix(one)) {
		t.Fatalf("name %q, prefix %q", name, SimProjectPrefix(one))
	}
	if strings.HasPrefix(SimCloneName(other, "ALE-12", "pilot-1"), SimProjectPrefix(one)) {
		t.Fatal("another project's clone matches this project's prefix")
	}
}

func TestValidateSimulatorLeases(t *testing.T) {
	valid := leaseState()
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid state: %v", err)
	}
	lease := func(s *State, i int) *SimLease { return &s.Simulators.Leases[i] }
	tests := []struct {
		name   string
		mutate func(*State)
		want   string
	}{
		{"unknown status", func(s *State) { lease(s, 0).Status = "lent" }, `simulator lease "sim-1" has unknown status "lent"`},
		{"duplicate lease id", func(s *State) { lease(s, 1).LeaseID = "sim-1" }, `simulator lease "sim-1" appears twice`},
		{"no holder", func(s *State) { lease(s, 0).AgentID = "" }, `simulator lease "sim-1" names neither an agent nor a stage`},
		{"two holders", func(s *State) { lease(s, 0).TaskKey = "drive" }, `simulator lease "sim-1" names both an agent and a stage`},
		{"wrong name", func(s *State) { lease(s, 0).Name = "polaris-x" }, `simulator lease "sim-1" clone is named "polaris-x", not "polaris-abcd1234-o-a"`},
		{"another project's name", func(s *State) { lease(s, 0).Name = "polaris-ffff0000-o-a" }, `not "polaris-abcd1234-o-a"`},
		{"no project", func(s *State) { lease(s, 0).Project = "" }, `simulator lease "sim-1" names no project`},
		{"held without a udid", func(s *State) { lease(s, 0).UDID = "" }, `simulator lease "sim-1" is held but has no udid`},
		{"unknown order", func(s *State) { lease(s, 0).OrderID = "gone" }, `simulator lease "sim-1" names order "gone", which is not in the state`},
		{"terminal order", func(s *State) {
			o := s.Orders["o"]
			o.Status = OrderCancelled
			o.Stages[0].Status = StageCancelled
			o.Stages[0].Attempts[0].Status = AttemptCancelled
			o.Agents[0].Status = AgentStopped
			o.Agents[0].Attempts[0].Status = AttemptCancelled
			s.Orders["o"] = o
		}, `simulator lease "sim-1" is held for order "o", which is cancelled`},
		{"agent not live", func(s *State) {
			o := s.Orders["o"]
			o.Agents[0].Status = AgentDone
			o.Agents[0].Attempts[0].Status = AttemptCompleted
			s.Orders["o"] = o
		}, `simulator lease "sim-1" is held for agent "a", which is done`},
		{"stage not running", func(s *State) { lease(s, 1).TaskKey = "verify-ios"; lease(s, 1).Name = "polaris-abcd1234-o-verify-ios" },
			`simulator lease "sim-2" is held for stage "verify-ios", which is not running`},
		{"two leases for one holder", func(s *State) {
			s.Simulators.Leases = append(s.Simulators.Leases, SimLease{LeaseID: "sim-3", OrderID: "o", AgentID: "a", Project: "abcd1234", Name: "polaris-abcd1234-o-a", Status: SimWaiting})
		}, `simulator leases "sim-1" and "sim-3" are both held for o/a`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := leaseState().Clone()
			tt.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCloneCopiesSimulatorLeases(t *testing.T) {
	s := leaseState()
	c := s.Clone()
	c.Simulators.Leases[0].UDID = "changed"
	if s.Simulators.Leases[0].UDID != "U1" {
		t.Fatal("Clone shares the leases slice")
	}
}
