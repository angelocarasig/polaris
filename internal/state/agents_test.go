package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAgentVisits(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 2, 10, minute, 0, 0, time.UTC) }
	resumed := AttemptNode{Status: AttemptFailed, Error: "exited without a report", StartedAt: at(0)}
	finished := func(minute int) AttemptNode { return AttemptNode{Status: AttemptCompleted, StartedAt: at(minute)} }
	tests := []struct {
		name  string
		agent AgentNode
		want  []time.Time
	}{
		{"queued, never started", AgentNode{Status: AgentQueued, RequestedAt: at(1)}, []time.Time{at(1)}},
		{"resumed within one visit", AgentNode{Status: AgentDone, Attempts: []AttemptNode{resumed, finished(5)}}, []time.Time{at(0)}},
		{"reopened after finishing", AgentNode{Status: AgentDone, Attempts: []AttemptNode{finished(0), finished(9)}}, []time.Time{at(0), at(9)}},
		{"retried after a crash", AgentNode{Status: AgentDone, Attempts: []AttemptNode{{Status: AttemptFailed, StartedAt: at(0)}, finished(3)}}, []time.Time{at(0)}},
		{"reopened, waiting for its session", AgentNode{Status: AgentQueued, ReopenPrompt: "fix it", RequestedAt: at(20), Attempts: []AttemptNode{finished(0)}}, []time.Time{at(0), at(20)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.agent.Visits(); !slices.Equal(got, tt.want) {
				t.Fatalf("Visits() = %v, want %v", got, tt.want)
			}
		})
	}
	if got := (AgentNode{Status: AgentStopped}).Visits(); got == nil {
		t.Fatal("Visits() is nil for an agent that never ran")
	}
}

// agentState is a valid state with one active order running agent "a" in
// session "s-a".
func agentState() State {
	return State{
		Orders: map[string]OrderNode{
			"o": {
				OrderID: "o",
				Status:  OrderActive,
				Stages: []StageNode{{StageIndex: 0, TaskKey: "drive", Status: StageRunning, Attempts: []AttemptNode{
					{AttemptID: "o-0-attempt-0", SessionID: "s-driver", Status: AttemptRunning},
				}}},
				Driver: &DriverNode{SessionID: "s-driver", Status: AgentRunning},
				Agents: []AgentNode{{
					ID: "a", Role: "student", Skill: "learn", Model: "m", Status: AgentRunning, SessionID: "s-a",
					Attempts: []AttemptNode{{AttemptID: "o-agent-a-0", SessionID: "s-a", Status: AttemptRunning}},
				}},
			},
		},
		AgentSessions: map[string]AgentRef{"s-a": {OrderID: "o", AgentID: "a"}},
	}
}

func TestValidateAgents(t *testing.T) {
	valid := agentState()
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid state: %v", err)
	}
	tests := []struct {
		name   string
		mutate func(*State)
		want   string
	}{
		{"terminal order with a live agent", func(s *State) {
			o := s.Orders["o"]
			o.Status = OrderCancelled
			o.Stages[0].Status = StageCancelled
			o.Stages[0].Attempts[0].Status = AttemptCancelled
			s.Orders["o"] = o
		}, `order "o" is cancelled but agent "a" is running`},
		{"too many live agents", func(s *State) {
			o := s.Orders["o"]
			for i := 0; i < MaxLiveAgents; i++ {
				o.Agents = append(o.Agents, AgentNode{ID: fmt.Sprintf("q%d", i), Role: "student", Skill: "learn", Model: "m", Status: AgentQueued})
			}
			s.Orders["o"] = o
		}, fmt.Sprintf(`order "o" has %d live agents, more than %d`, MaxLiveAgents+1, MaxLiveAgents)},
		{"unknown driver status", func(s *State) {
			o := s.Orders["o"]
			o.Driver = &DriverNode{SessionID: "s-driver", Status: "idle"}
			s.Orders["o"] = o
		}, `order "o" driver has unknown status "idle"`},
		{"session for an unknown agent", func(s *State) {
			s.AgentSessions["s-x"] = AgentRef{OrderID: "o", AgentID: "x"}
		}, `agent session "s-x" names agent "x" of order "o", which has no such agent`},
		{"session the agent never ran", func(s *State) {
			s.AgentSessions["s-other"] = AgentRef{OrderID: "o", AgentID: "a"}
		}, `agent session "s-other" names agent "a" of order "o", which has no attempt with that session`},
		{"agent session missing from the map", func(s *State) {
			delete(s.AgentSessions, "s-a")
		}, `agent "a" of order "o" ran session "s-a", which agent_sessions does not list`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := agentState().Clone()
			tt.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCloneCopiesAgentSessions(t *testing.T) {
	s := agentState()
	c := s.Clone()
	c.AgentSessions["s-b"] = AgentRef{OrderID: "o", AgentID: "b"}
	if _, shared := s.AgentSessions["s-b"]; shared {
		t.Fatal("clone shares agent_sessions with the original")
	}
}
