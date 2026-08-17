package reducer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

const agentOrderID = "ALE-12"

// agentOrder is an active delivery order, its driver stage running, with no
// agents yet.
func agentOrder() state.State {
	drive := stageNode(0, "drive", "", state.StageRunning)
	drive.Attempts = []state.AttemptNode{{AttemptID: agentOrderID + "-0-attempt-0", SessionID: "s-driver", Status: state.AttemptRunning}}
	return state.State{Orders: map[string]state.OrderNode{
		agentOrderID: {
			OrderID:  agentOrderID,
			Status:   state.OrderActive,
			Stages:   []state.StageNode{drive},
			Delivery: &state.OrderDeliveryNode{Branch: "ale-12-reader-zoom", BaseSHA: "base"},
		},
	}}
}

func requestAgent(id string, extra map[string]any) map[string]any {
	payload := map[string]any{
		"order_id": agentOrderID, "agent_id": id, "role": "student", "skill": "learn",
		"model": "claude-haiku-5-5", "effort": "low", "brief_path": ".polaris/state/orders/ALE-12/" + id + "/brief.md",
		"goal": "zoom works on every page",
	}
	for k, v := range extra {
		payload[k] = v
	}
	return payload
}

func agentEvent(id ingest.EventID, eventType ingest.EventType, payload map[string]any) ingest.StateEvent {
	return mustStateEvent(id, eventType, payload, fixtureTime().Add(time.Duration(id)*time.Minute))
}

func agentByID(t *testing.T, s state.State, id string) state.AgentNode {
	t.Helper()
	for _, agent := range s.Orders[agentOrderID].Agents {
		if agent.ID == id {
			return agent
		}
	}
	t.Fatalf("agent %q not in order %s", id, agentOrderID)
	return state.AgentNode{}
}

func TestAgentRequestedQueuesAgentAndPlansItsEffects(t *testing.T) {
	tests := []struct {
		name       string
		branch     string
		wantBranch string
		wantKinds  []EffectType
	}{
		{"on the order branch", "order", "ale-12-reader-zoom", []EffectType{EffectAgentSpawn}},
		{"on a sub-branch", "sub", "ale-12-reader-zoom--tutor-1", []EffectType{EffectAgentWorktree, EffectAgentSpawn}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := agentEvent(1, ingest.EventAgentRequested, requestAgent("tutor-1", map[string]any{"branch": tt.branch, "role": "teacher", "skill": "tutor"}))
			next, effects, err := Reduce(agentOrder(), event)
			if err != nil {
				t.Fatalf("Reduce: %v", err)
			}
			if err := next.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			want := state.AgentNode{
				ID: "tutor-1", Role: "teacher", Skill: "tutor", Model: "claude-haiku-5-5", Effort: "low",
				Status: state.AgentQueued, Branch: tt.wantBranch,
				BriefPath: ".polaris/state/orders/ALE-12/tutor-1/brief.md", Goal: "zoom works on every page",
				RequestedAt: event.Timestamp, LastActivity: event.Timestamp,
			}
			if got := agentByID(t, next, "tutor-1"); !reflect.DeepEqual(got, want) {
				t.Fatalf("agent = %+v, want %+v", got, want)
			}
			kinds := make([]EffectType, 0, len(effects))
			for _, e := range effects {
				kinds = append(kinds, e.Type)
				if effectOrderIDForTest(t, e) != agentOrderID {
					t.Fatalf("effect %s does not name the order", e.Type)
				}
			}
			if !reflect.DeepEqual(kinds, tt.wantKinds) {
				t.Fatalf("effects = %v, want %v", kinds, tt.wantKinds)
			}
		})
	}
}

func effectOrderIDForTest(t *testing.T, e Effect) string {
	t.Helper()
	var payload AgentEffectPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		t.Fatalf("decode %s payload: %v", e.Type, err)
	}
	if payload.AgentID == "" {
		t.Fatalf("effect %s does not name the agent", e.Type)
	}
	return payload.OrderID
}

// Agents are idempotent by ID: a repeated request changes nothing and
// plans nothing, even after the agent finished.
func TestAgentRequestedIsIdempotentByID(t *testing.T) {
	first := reduceAll(t, agentOrder(), agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)))
	for _, status := range []string{"queued", "done"} {
		current := first
		if status == "done" {
			current = reduceAll(t, first,
				agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
				agentEvent(3, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}),
			)
		}
		next, effects, err := Reduce(current, agentEvent(9, ingest.EventAgentRequested, requestAgent("student-1", map[string]any{"model": "claude-opus-5-5"})))
		if err != nil {
			t.Fatalf("%s: repeat request: %v", status, err)
		}
		if len(effects) != 0 || !reflect.DeepEqual(next.Orders, current.Orders) {
			t.Fatalf("%s: repeat request changed the order or planned %d effects", status, len(effects))
		}
	}
}

// TestAgentRequestedCapsLiveAgents allows six live agents per order. The
// seventh is refused with the cap and the live agents named; a finished
// agent frees its place.
func TestAgentRequestedCapsLiveAgents(t *testing.T) {
	current := agentOrder()
	for i := 1; i <= MaxLiveAgents; i++ {
		current = reduceAll(t, current, agentEvent(ingest.EventID(i), ingest.EventAgentRequested, requestAgent(fmt.Sprintf("student-%d", i), nil)))
	}
	current = reduceAll(t, current,
		agentEvent(20, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
	)

	_, _, err := Reduce(current, agentEvent(21, ingest.EventAgentRequested, requestAgent("student-7", nil)))
	if err == nil {
		t.Fatal("seventh live agent accepted")
	}
	for _, want := range []string{"6 live agents", "student-1 (student, running)", "student-6 (student, queued)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err, want)
		}
	}

	current = reduceAll(t, current, agentEvent(22, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}))
	next := reduceAll(t, current, agentEvent(23, ingest.EventAgentRequested, requestAgent("student-7", nil)))
	if got := agentByID(t, next, "student-7").Status; got != state.AgentQueued {
		t.Fatalf("student-7 status = %q, want queued once a place is free", got)
	}
}

func TestAgentRequestedRefusals(t *testing.T) {
	closed := agentOrder()
	order := closed.Orders[agentOrderID]
	order.Status = state.OrderCancelled
	order.Stages[0].Status = state.StageCancelled
	closed.Orders[agentOrderID] = order

	noBranch := agentOrder()
	order = noBranch.Orders[agentOrderID]
	order.Delivery = nil
	noBranch.Orders[agentOrderID] = order

	tests := []struct {
		name    string
		current state.State
		payload map[string]any
		want    string
	}{
		{"unknown order", agentOrder(), requestAgent("a", map[string]any{"order_id": "ALE-99"}), `order "ALE-99" not found`},
		{"finished order", closed, requestAgent("a", nil), `order "ALE-12" is cancelled`},
		{"no id", agentOrder(), requestAgent("", nil), "agent id is empty"},
		{"id unfit for a branch", agentOrder(), requestAgent("Tutor 1", nil), `agent id "Tutor 1" has characters other than a-z, 0-9 and -`},
		{"no role", agentOrder(), requestAgent("a", map[string]any{"role": ""}), `agent "a" has no role`},
		{"no skill", agentOrder(), requestAgent("a", map[string]any{"skill": " "}), `agent "a" has no skill`},
		{"no model", agentOrder(), requestAgent("a", map[string]any{"model": ""}), `agent "a" has no model`},
		{"unknown branch", agentOrder(), requestAgent("a", map[string]any{"branch": "main"}), `agent "a" branch "main" is neither order nor sub`},
		{"sub-branch without an order branch", noBranch, requestAgent("a", map[string]any{"branch": "sub"}), `order "ALE-12" has no branch to start agent "a"'s sub-branch from`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Reduce(tt.current, agentEvent(1, ingest.EventAgentRequested, tt.payload))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestAgentStatusTransitions walks every agent event from every status: the
// moves the lifecycle allows, and the events a status ignores.
func TestAgentStatusTransitions(t *testing.T) {
	// reach brings an agent to status with events.
	reach := map[state.AgentStatus][]ingest.EventType{
		state.AgentQueued:  nil,
		state.AgentRunning: {ingest.EventAgentStarted},
		state.AgentBlocked: {ingest.EventAgentStarted, "blocked_report"},
		state.AgentDone:    {ingest.EventAgentStarted, ingest.EventAgentFinished},
		state.AgentFailed:  {ingest.EventAgentFailed},
		state.AgentStopped: {ingest.EventAgentStopped},
	}
	payloadFor := func(event ingest.EventType) (ingest.EventType, map[string]any) {
		p := map[string]any{"order_id": agentOrderID, "agent_id": "a"}
		switch event {
		case ingest.EventAgentStarted:
			p["session_id"] = "s-a"
			p["worktree"] = "ale-12--a"
		case "blocked_report":
			p["report_path"] = ".polaris/state/orders/ALE-12/a/report.md"
			p["blocked"] = true
			return ingest.EventAgentReported, p
		case ingest.EventAgentReported:
			p["report_path"] = ".polaris/state/orders/ALE-12/a/report.md"
		case ingest.EventAgentFailed:
			p["error"] = "session exited with status 1"
		case ingest.EventAgentStopped:
			p["reason"] = "the driver stopped it"
		}
		return event, p
	}
	at := func(status state.AgentStatus) state.State {
		current := reduceAll(t, agentOrder(), agentEvent(1, ingest.EventAgentRequested, requestAgent("a", nil)))
		for i, event := range reach[status] {
			eventType, payload := payloadFor(event)
			current = reduceAll(t, current, agentEvent(ingest.EventID(2+i), eventType, payload))
		}
		if got := agentByID(t, current, "a").Status; got != status {
			t.Fatalf("reached %q, want %q", got, status)
		}
		return current
	}

	live := []state.AgentStatus{state.AgentQueued, state.AgentRunning, state.AgentBlocked}
	terminal := []state.AgentStatus{state.AgentDone, state.AgentFailed, state.AgentStopped}
	// want[event][from] is the status after event; a missing entry means
	// the event leaves the agent as it is.
	want := map[ingest.EventType]map[state.AgentStatus]state.AgentStatus{
		ingest.EventAgentStarted:  {state.AgentQueued: state.AgentRunning},
		ingest.EventAgentReported: {state.AgentRunning: state.AgentRunning, state.AgentBlocked: state.AgentBlocked},
		"blocked_report":          {state.AgentRunning: state.AgentBlocked, state.AgentBlocked: state.AgentBlocked},
		ingest.EventAgentSteered:  {state.AgentRunning: state.AgentRunning, state.AgentBlocked: state.AgentRunning},
		ingest.EventAgentFinished: {state.AgentRunning: state.AgentDone, state.AgentBlocked: state.AgentDone},
		ingest.EventAgentFailed:   {state.AgentQueued: state.AgentFailed, state.AgentRunning: state.AgentFailed, state.AgentBlocked: state.AgentFailed},
		ingest.EventAgentStopped:  {state.AgentQueued: state.AgentStopped, state.AgentRunning: state.AgentStopped, state.AgentBlocked: state.AgentStopped},
	}
	for event, moves := range want {
		for _, from := range append(append([]state.AgentStatus{}, live...), terminal...) {
			t.Run(fmt.Sprintf("%s from %s", event, from), func(t *testing.T) {
				current := at(from)
				eventType, payload := payloadFor(event)
				next, effects, err := Reduce(current, agentEvent(50, eventType, payload))
				if err != nil {
					t.Fatalf("Reduce: %v", err)
				}
				if len(effects) != 0 {
					t.Fatalf("planned %d effects", len(effects))
				}
				if err := next.Validate(); err != nil {
					t.Fatalf("Validate: %v", err)
				}
				to, moved := moves[from]
				if !moved {
					if !reflect.DeepEqual(next.Orders, current.Orders) {
						t.Fatalf("%s changed an agent that is %s", event, from)
					}
					return
				}
				agent := agentByID(t, next, "a")
				if agent.Status != to {
					t.Fatalf("status = %q, want %q", agent.Status, to)
				}
				if !agent.LastActivity.Equal(fixtureTime().Add(50 * time.Minute)) {
					t.Fatalf("last activity = %v, want the event's time", agent.LastActivity)
				}
			})
		}
	}
}

// TestAgentLifecycleRecordsItsRun follows one agent from request to done:
// its session, worktree, report and attempt.
func TestAgentLifecycleRecordsItsRun(t *testing.T) {
	next := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("a", map[string]any{"branch": "sub"})),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s-a", "worktree": "ale-12--a"}),
		agentEvent(3, ingest.EventAgentReported, map[string]any{"order_id": agentOrderID, "agent_id": "a", "report_path": "r.md"}),
		agentEvent(4, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "a"}),
	)
	agent := agentByID(t, next, "a")
	if agent.Status != state.AgentDone || agent.SessionID != "s-a" || agent.Worktree != "ale-12--a" || agent.ReportPath != "r.md" {
		t.Fatalf("agent = %+v", agent)
	}
	if !agent.StartedAt.Equal(fixtureTime().Add(2 * time.Minute)) {
		t.Fatalf("started at = %v", agent.StartedAt)
	}
	want := []state.AttemptNode{{
		AttemptID: "ALE-12-agent-a-0", SessionID: "s-a", Status: state.AttemptCompleted,
		StartedAt: fixtureTime().Add(2 * time.Minute), CompletedAt: fixtureTime().Add(4 * time.Minute), WorktreeName: "ale-12--a",
	}}
	if !reflect.DeepEqual(agent.Attempts, want) {
		t.Fatalf("attempts = %+v, want %+v", agent.Attempts, want)
	}

	failed := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("b", nil)),
		agentEvent(2, ingest.EventAgentFailed, map[string]any{"order_id": agentOrderID, "agent_id": "b", "error": "spawn: claude not found"}),
	)
	if got := agentByID(t, failed, "b").Attempts; len(got) != 1 || got[0].Status != state.AttemptFailed || got[0].Error != "spawn: claude not found" {
		t.Fatalf("failed attempts = %+v, want the spawn error recorded", got)
	}
}

func TestAgentEventsForUnknownAgents(t *testing.T) {
	for _, event := range []ingest.EventType{
		ingest.EventAgentStarted, ingest.EventAgentReported, ingest.EventAgentFinished,
		ingest.EventAgentFailed, ingest.EventAgentStopped, ingest.EventAgentSteered,
	} {
		_, _, err := Reduce(agentOrder(), agentEvent(1, event, map[string]any{"order_id": agentOrderID, "agent_id": "ghost"}))
		if err == nil || !strings.Contains(err.Error(), `agent "ghost" not found in order "ALE-12"`) {
			t.Errorf("%s: err = %v, want agent not found", event, err)
		}
	}
}
