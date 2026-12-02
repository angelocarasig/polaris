package reducer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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

// subBranch puts a requested agent on a sub-branch, where any number of
// writers may run.
var subBranch = map[string]any{"branch": "sub"}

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

// Agents are idempotent by ID: a repeated request for a live agent, or one
// that finished its work, changes nothing and plans nothing. Only a failed or
// stopped agent is requested again (TestAgentRetryAfterFailureOrStop).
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

// TestAgentRequestedCapsLiveAgents allows MaxLiveAgents live agents per order.
// One more is refused with the cap and the live agents named; a finished
// agent frees its place.
func TestAgentRequestedCapsLiveAgents(t *testing.T) {
	current := agentOrder()
	for i := 1; i <= state.MaxLiveAgents; i++ {
		current = reduceAll(t, current, agentEvent(ingest.EventID(i), ingest.EventAgentRequested, requestAgent(fmt.Sprintf("student-%d", i), subBranch)))
	}
	current = reduceAll(t, current,
		agentEvent(20, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
	)

	_, _, err := Reduce(current, agentEvent(21, ingest.EventAgentRequested, requestAgent(fmt.Sprintf("student-%d", state.MaxLiveAgents+1), subBranch)))
	if err == nil {
		t.Fatal("live agent past the cap accepted")
	}
	for _, want := range []string{
		fmt.Sprintf("%d live agents", state.MaxLiveAgents),
		"student-1 (student, running)",
		fmt.Sprintf("student-%d (student, queued)", state.MaxLiveAgents),
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err, want)
		}
	}

	current = reduceAll(t, current, agentEvent(22, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}))
	extra := fmt.Sprintf("student-%d", state.MaxLiveAgents+1)
	next := reduceAll(t, current, agentEvent(23, ingest.EventAgentRequested, requestAgent(extra, subBranch)))
	if got := agentByID(t, next, extra).Status; got != state.AgentQueued {
		t.Fatalf("%s status = %q, want queued once a place is free", extra, got)
	}
}

// TestAnEarlierSessionsExitLeavesTheRetryAlone ignores agent_finished and
// agent_failed from a session that is not the agent's current one: a
// stopped agent's old session can exit after the agent was requested again.
func TestAnEarlierSessionsExitLeavesTheRetryAlone(t *testing.T) {
	started := map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}
	retried := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)),
		agentEvent(2, ingest.EventAgentStarted, started),
		agentEvent(3, ingest.EventAgentStopped, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}),
		agentEvent(4, ingest.EventAgentRequested, requestAgent("student-1", nil)),
	)
	running := reduceAll(t, retried, agentEvent(5, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s2"}))
	for name, current := range map[string]state.State{"queued retry": retried, "running retry": running} {
		for _, eventType := range []ingest.EventType{ingest.EventAgentFinished, ingest.EventAgentFailed} {
			next, _, err := Reduce(current, agentEvent(9, eventType, map[string]any{
				"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1", "error": "session s1 ended terminated",
			}))
			if err != nil {
				t.Fatalf("%s, %s: %v", name, eventType, err)
			}
			if !reflect.DeepEqual(next.Orders, current.Orders) {
				t.Fatalf("%s: %s from the old session changed the retry: %+v", name, eventType, agentByID(t, next, "student-1"))
			}
		}
	}
	// The current session's exit still counts.
	done := reduceAll(t, running, agentEvent(6, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s2"}))
	if got := agentByID(t, done, "student-1").Status; got != state.AgentDone {
		t.Fatalf("status = %q, want done", got)
	}
}

// TestOrderLeavingTheStateDropsItsAgentSessions drops the sessions of an
// order's agents from agent_sessions when the order is removed or
// archived, so the state stays valid.
func TestOrderLeavingTheStateDropsItsAgentSessions(t *testing.T) {
	base := agentOrder()
	order := base.Orders[agentOrderID]
	order.Delivery = nil // archive keeps an order with a branch
	base.Orders[agentOrderID] = order
	ran := reduceAll(t, base,
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
		agentEvent(3, ingest.EventOrderCancelled, map[string]any{"order_id": agentOrderID}),
	)
	if _, ok := ran.AgentSessions["s1"]; !ok {
		t.Fatal("agent_sessions lacks s1 before the order leaves")
	}
	for _, eventType := range []ingest.EventType{ingest.EventOrderRemoved, ingest.EventOrderArchived} {
		next := reduceAll(t, ran, agentEvent(4, eventType, map[string]any{"order_id": agentOrderID}))
		if _, ok := next.Orders[agentOrderID]; ok {
			t.Fatalf("%s kept the order", eventType)
		}
		if err := next.Validate(); err != nil {
			t.Fatalf("%s: Validate: %v", eventType, err)
		}
		if _, ok := next.AgentSessions["s1"]; ok {
			t.Fatalf("%s kept s1 in agent_sessions", eventType)
		}
	}
}

// TestFinishingWhileBlockedStaysVisible keeps when an agent blocked on the
// driver in its record when it finishes still blocked, and notes it on the
// run; a steer unblocks it and clears the mark.
func TestFinishingWhileBlockedStaysVisible(t *testing.T) {
	blockedEvent := agentEvent(3, ingest.EventAgentReported, map[string]any{
		"order_id": agentOrderID, "agent_id": "student-1", "report_path": "r.md", "blocked": true,
	})
	blocked := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
		blockedEvent,
	)
	if got := agentByID(t, blocked, "student-1").BlockedAt; !got.Equal(blockedEvent.Timestamp) {
		t.Fatalf("blocked_at = %v, want %v", got, blockedEvent.Timestamp)
	}

	done := reduceAll(t, blocked, agentEvent(4, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}))
	agent := agentByID(t, done, "student-1")
	if agent.Status != state.AgentDone || !agent.BlockedAt.Equal(blockedEvent.Timestamp) {
		t.Fatalf("finished agent = %q, blocked_at %v; want done with blocked_at kept", agent.Status, agent.BlockedAt)
	}
	if last := agent.Attempts[len(agent.Attempts)-1]; !strings.Contains(last.Reason, "blocked") {
		t.Fatalf("last run reason = %q, want a note that it finished blocked", last.Reason)
	}

	steered := reduceAll(t, blocked, agentEvent(4, ingest.EventAgentSteered, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}))
	if got := agentByID(t, steered, "student-1"); got.Status != state.AgentRunning || !got.BlockedAt.IsZero() {
		t.Fatalf("steered agent = %q, blocked_at %v; want running and unblocked", got.Status, got.BlockedAt)
	}
}

// TestAgentResumedStartsANewRunOfTheSameRequest records a session that
// exited without a report and the session that resumes it: the agent stays
// running on the new session, the old run ends with the reason, and the
// resume is counted. A retry starts the count again.
func TestAgentResumedStartsANewRunOfTheSameRequest(t *testing.T) {
	requested := agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", map[string]any{
		"criteria": []string{"zoom works on every page", "tests pass"},
	}))
	running := reduceAll(t, agentOrder(),
		requested,
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}),
	)
	if got := agentByID(t, running, "student-1").Criteria; !reflect.DeepEqual(got, []string{"zoom works on every page", "tests pass"}) {
		t.Fatalf("criteria = %q", got)
	}
	resumed := reduceAll(t, running, agentEvent(3, ingest.EventAgentResumed, map[string]any{
		"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s2", "reason": "exited without a report",
	}))
	if err := resumed.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	agent := agentByID(t, resumed, "student-1")
	if agent.Status != state.AgentRunning || agent.SessionID != "s2" || agent.Resumes != 1 || len(agent.Attempts) != 2 {
		t.Fatalf("agent = %q on %q, resumes %d, %d runs; want running on s2, 1 resume, 2 runs", agent.Status, agent.SessionID, agent.Resumes, len(agent.Attempts))
	}
	if first := agent.Attempts[0]; first.Status != state.AttemptFailed || first.Error != "exited without a report" {
		t.Fatalf("first run = %+v, want failed: exited without a report", first)
	}
	if ref := resumed.AgentSessions["s2"]; ref.AgentID != "student-1" {
		t.Fatalf("agent_sessions[s2] = %+v", ref)
	}
	// The old session's late exit leaves the resumed run alone.
	late := reduceAll(t, resumed, agentEvent(4, ingest.EventAgentFailed, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s1"}))
	if got := agentByID(t, late, "student-1").Status; got != state.AgentRunning {
		t.Fatalf("status after the old session's exit = %q, want running", got)
	}

	retried := reduceAll(t, resumed,
		agentEvent(5, ingest.EventAgentStopped, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}),
		agentEvent(6, ingest.EventAgentRequested, requestAgent("student-1", nil)),
	)
	if got := agentByID(t, retried, "student-1").Resumes; got != 0 {
		t.Fatalf("resumes after a retry = %d, want 0", got)
	}
}

// TestOneWriterOnTheOrderBranch lets at most one live agent with a writing
// role work on the order branch; read-only roles share it freely, and a
// writer on a sub-branch is not counted. The refusal names the live writer
// and the way out.
func TestOneWriterOnTheOrderBranch(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)),
		agentEvent(2, ingest.EventAgentRequested, requestAgent("reviewer-1", map[string]any{"role": "reviewer"})),
		agentEvent(3, ingest.EventAgentRequested, requestAgent("tester-1", map[string]any{"role": "tester", "branch": "sub"})),
	)
	for _, role := range []string{"student", "tester", "scribe", "chronicler", "pilot"} {
		_, _, err := Reduce(current, agentEvent(4, ingest.EventAgentRequested, requestAgent(role+"-9", map[string]any{"role": role})))
		if err == nil {
			t.Fatalf("second %s writer on the order branch accepted", role)
		}
		for _, want := range []string{"student-1 (student, queued)", "--branch sub"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: err = %q, want it to contain %q", role, err, want)
			}
		}
	}
	for _, role := range []string{"gatherer", "reviewer", "auditor", "teacher", "profiler"} {
		reduceAll(t, current, agentEvent(4, ingest.EventAgentRequested, requestAgent(role+"-9", map[string]any{"role": role})))
	}
	reduceAll(t, current, agentEvent(4, ingest.EventAgentRequested, requestAgent("scribe-9", map[string]any{"role": "scribe", "branch": "sub"})))

	// Once the writer ends, another may take the order branch.
	current = reduceAll(t, current, agentEvent(5, ingest.EventAgentStopped, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}))
	reduceAll(t, current, agentEvent(6, ingest.EventAgentRequested, requestAgent("pilot-1", map[string]any{"role": "pilot"})))
}

// TestNoOrderBranchWriterWhileTheBranchIsRewritten refuses a writer on the
// order branch while land or resolve runs, or a rebase is in flight, since
// each rewrites the branch under it; read-only agents and sub-branch writers
// are still accepted.
func TestNoOrderBranchWriterWhileTheBranchIsRewritten(t *testing.T) {
	landing := agentOrder()
	order := landing.Orders[agentOrderID]
	order.Status = state.OrderLanding
	order.Stages[0].Status = state.StageCompleted
	land := stageNode(1, "land", "", state.StageRunning)
	land.Kind = state.StageKindLand
	order.Stages = append(order.Stages, land)
	landing.Orders[agentOrderID] = order

	resolving := agentOrder()
	order = resolving.Orders[agentOrderID]
	order.Stages[0].Status = state.StageCompleted
	resolve := stageNode(1, "resolve", "", state.StageDispatching)
	resolve.Kind = state.StageKindResolve
	order.Stages = append(order.Stages, resolve)
	resolving.Orders[agentOrderID] = order

	rebasing := agentOrder()
	order = rebasing.Orders[agentOrderID]
	order.Stages[0].Status = state.StageCompleted
	order.Delivery.SyncPending = true
	rebasing.Orders[agentOrderID] = order

	for name, tc := range map[string]struct {
		current state.State
		want    string
	}{
		"land":    {landing, "land stage"},
		"resolve": {resolving, "resolve stage"},
		"rebase":  {rebasing, "rebase"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Reduce(tc.current, agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)))
			if err == nil {
				t.Fatal("a writer on the order branch was accepted while the branch is rewritten")
			}
			for _, want := range []string{tc.want, "--branch sub"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %q, want it to contain %q", err, want)
				}
			}
			reduceAll(t, tc.current, agentEvent(1, ingest.EventAgentRequested, requestAgent("reviewer-1", map[string]any{"role": "reviewer"})))
			reduceAll(t, tc.current, agentEvent(1, ingest.EventAgentRequested, requestAgent("student-2", subBranch)))
		})
	}

	// A rebase deferred while a stage runs is not in flight: the driver may
	// still start writers.
	deferred := agentOrder()
	order = deferred.Orders[agentOrderID]
	order.Delivery.SyncPending = true
	deferred.Orders[agentOrderID] = order
	reduceAll(t, deferred, agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)))
}

// TestRebaseWaitsForTheOrderBranchWriter defers the rebase of an order
// whose writer works on the order branch, as for a running stage, and
// starts it once the writer ends.
func TestRebaseWaitsForTheOrderBranchWriter(t *testing.T) {
	current := agentOrder()
	order := current.Orders[agentOrderID]
	order.Stages[0].Status = state.StageCompleted
	order.Status = state.OrderInReview
	current.Orders[agentOrderID] = order
	current.MainHeadSHA = "base"
	current = reduceAll(t, current,
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", nil)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1", "worktree": "ale-12"}),
	)

	next, effects, err := Reduce(current, agentEvent(3, ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if !next.Orders[agentOrderID].Delivery.SyncPending || hasEffect(effects, EffectRebaseOrder) {
		t.Fatalf("sync pending %v, effects %v; want the rebase owed but not started while the writer runs",
			next.Orders[agentOrderID].Delivery.SyncPending, effectTypes(effects))
	}

	_, effects, err = Reduce(next, agentEvent(4, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if !hasEffect(effects, EffectRebaseOrder) {
		t.Fatalf("effects %v after the writer ended, want the owed rebase", effectTypes(effects))
	}
}

func hasEffect(effects []Effect, kind EffectType) bool {
	return slices.Contains(effectTypes(effects), kind)
}

func effectTypes(effects []Effect) []EffectType {
	kinds := make([]EffectType, 0, len(effects))
	for _, e := range effects {
		kinds = append(kinds, e.Type)
	}
	return kinds
}

// doneStudent is the order with student-1 finished on a sub-branch, its
// report registered.
func doneStudent(t *testing.T) state.State {
	t.Helper()
	return reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", subBranch)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1", "worktree": "ale-12--student-1", "base_sha": "b0"}),
		agentEvent(3, ingest.EventAgentReported, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "report_path": "/r/student-1.md"}),
		agentEvent(4, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1"}),
	)
}

// TestAgentReopenedQueuesTheAgentWithItsCorrections queues a finished
// agent again with the message it must act on: its report no longer
// counts, its sub-branch and earlier run are kept, and its next start
// clears the message.
func TestAgentReopenedQueuesTheAgentWithItsCorrections(t *testing.T) {
	current := doneStudent(t)
	next, effects, err := Reduce(current, agentEvent(5, ingest.EventAgentReopened, map[string]any{
		"order_id": agentOrderID, "agent_id": "student-1", "reason": "rename Zoom to Pinch",
	}))
	if err != nil {
		t.Fatal(err)
	}
	a := agentByID(t, next, "student-1")
	if a.Status != state.AgentQueued || a.ReopenPrompt != "rename Zoom to Pinch" || a.ReportPath != "" ||
		a.BaseSHA != "b0" || a.SessionID != "s-1" || len(a.Attempts) != 1 || a.Attempts[0].Status != state.AttemptCompleted {
		t.Fatalf("reopened agent = %+v", a)
	}
	assertEffectTypes(t, effects, EffectAgentSpawn)

	next = reduceAll(t, next, agentEvent(6, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-2", "worktree": "ale-12--student-1"}))
	if a := agentByID(t, next, "student-1"); a.Status != state.AgentRunning || a.ReopenPrompt != "" || a.SessionID != "s-2" || len(a.Attempts) != 2 {
		t.Fatalf("restarted agent = %+v, want running on s-2 with the message cleared", a)
	}
}

// TestAgentRecordsItsSpawner records which agent spawned an agent, empty
// for the driver, and refuses a spawner the order does not have.
func TestAgentRecordsItsSpawner(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("tutor-1", map[string]any{"role": "teacher"})),
		agentEvent(2, ingest.EventAgentRequested, requestAgent("student-1", map[string]any{"branch": "sub", "spawned_by": "tutor-1"})),
	)
	if got := agentByID(t, current, "student-1").SpawnedBy; got != "tutor-1" {
		t.Fatalf("student-1 spawned by %q, want tutor-1", got)
	}
	if got := agentByID(t, current, "tutor-1").SpawnedBy; got != "" {
		t.Fatalf("tutor-1 spawned by %q, want the driver (empty)", got)
	}
	_, _, err := Reduce(current, agentEvent(3, ingest.EventAgentRequested, requestAgent("student-2", map[string]any{"branch": "sub", "spawned_by": "ghost"})))
	if err == nil || !strings.Contains(err.Error(), `spawned by "ghost"`) {
		t.Fatalf("spawn by an agent the order lacks: %v", err)
	}
}

// TestOnlyTheSpawnerOrTheDriverReopens lets an agent's spawner, its
// teacher, or the driver reopen it, and refuses any other agent.
func TestOnlyTheSpawnerOrTheDriverReopens(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("tutor-1", map[string]any{"role": "teacher"})),
		agentEvent(2, ingest.EventAgentRequested, requestAgent("tutor-2", map[string]any{"role": "teacher"})),
		agentEvent(3, ingest.EventAgentRequested, requestAgent("student-1", map[string]any{"branch": "sub", "spawned_by": "tutor-1"})),
		agentEvent(4, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1", "worktree": "w"}),
		agentEvent(5, ingest.EventAgentReported, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "report_path": "/r.md"}),
		agentEvent(6, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1"}),
	)
	reopen := func(caller string) error {
		_, _, err := Reduce(current, agentEvent(7, ingest.EventAgentReopened, map[string]any{
			"order_id": agentOrderID, "agent_id": "student-1", "reason": "fix it", "caller": caller,
		}))
		return err
	}
	if err := reopen("tutor-2"); err == nil || !strings.Contains(err.Error(), "only tutor-1 or the driver may reopen it") {
		t.Fatalf("reopen by tutor-2: %v", err)
	}
	for _, caller := range []string{"tutor-1", ""} {
		if err := reopen(caller); err != nil {
			t.Fatalf("reopen by %q: %v", caller, err)
		}
	}
}

// TestAgentReopenedResetsTheResumeBudget gives each correction round its
// own resumes: a reopened agent starts again from none.
func TestAgentReopenedResetsTheResumeBudget(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("student-1", subBranch)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-1", "worktree": "w"}),
		agentEvent(3, ingest.EventAgentResumed, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-2"}),
		agentEvent(4, ingest.EventAgentResumed, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-3"}),
		agentEvent(5, ingest.EventAgentReported, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "report_path": "/r.md"}),
		agentEvent(6, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "session_id": "s-3"}),
	)
	if got := agentByID(t, current, "student-1").Resumes; got != 2 {
		t.Fatalf("resumes before the reopen = %d, want 2", got)
	}
	current = reduceAll(t, current, agentEvent(7, ingest.EventAgentReopened, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "reason": "fix it"}))
	if got := agentByID(t, current, "student-1").Resumes; got != 0 {
		t.Fatalf("resumes after the reopen = %d, want 0", got)
	}
}

// TestDiscardedAgentCannotBeReopened refuses to reopen a finished agent
// whose work was rejected: its branch and worktree are gone.
func TestDiscardedAgentCannotBeReopened(t *testing.T) {
	current := reduceAll(t, doneStudent(t), agentEvent(10, ingest.EventAgentDiscarded, map[string]any{"order_id": agentOrderID, "agent_id": "student-1"}))
	_, _, err := Reduce(current, agentEvent(11, ingest.EventAgentReopened, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "reason": "fix it"}))
	if err == nil || !strings.Contains(err.Error(), "discarded") {
		t.Fatalf("reopen of a discarded agent: %v, want a refusal saying it was discarded", err)
	}
}

// TestNoNewAgentsOnceTheDriverIsReady refuses to spawn or reopen an agent
// once the order's current driver has run polaris order ready; a later
// round's driver, a new session, may again.
func TestNoNewAgentsOnceTheDriverIsReady(t *testing.T) {
	current := doneStudent(t)
	order := current.Orders[agentOrderID]
	order.Stages[0].Kind = state.StageKindDrive
	current.Orders[agentOrderID] = order
	current = reduceAll(t, current, agentEvent(10, ingest.EventDriverReady, map[string]any{"order_id": agentOrderID, "session_id": "s-driver"}))
	if _, _, err := Reduce(current, agentEvent(11, ingest.EventAgentRequested, requestAgent("student-2", subBranch))); err == nil ||
		!strings.Contains(err.Error(), "polaris order ready") {
		t.Fatalf("spawn after order ready: %v", err)
	}
	if _, _, err := Reduce(current, agentEvent(11, ingest.EventAgentReopened, map[string]any{"order_id": agentOrderID, "agent_id": "student-1", "reason": "x"})); err == nil ||
		!strings.Contains(err.Error(), "polaris order ready") {
		t.Fatalf("reopen after order ready: %v", err)
	}

	// Rework: a new drive stage runs another driver session.
	order = current.Orders[agentOrderID]
	order.Stages[0].Status = state.StageCompleted
	rework := stageNode(1, "drive", "", state.StageRunning)
	rework.Kind = state.StageKindDrive
	rework.ReviewRound = 1
	rework.Attempts = []state.AttemptNode{{AttemptID: agentOrderID + "-1-attempt-0", SessionID: "s-driver-2", Status: state.AttemptRunning}}
	order.Stages = append(order.Stages, rework)
	current.Orders[agentOrderID] = order
	reduceAll(t, current, agentEvent(12, ingest.EventAgentRequested, requestAgent("student-2", subBranch)))
}

// TestAgentReopenedRefusals refuses to reopen an agent that is live or
// that failed or was stopped (spawn it again instead), one with no message,
// and one past the order's cap of live agents.
func TestAgentReopenedRefusals(t *testing.T) {
	reopen := func(current state.State, agentID, message string) error {
		_, _, err := Reduce(current, agentEvent(20, ingest.EventAgentReopened, map[string]any{
			"order_id": agentOrderID, "agent_id": agentID, "reason": message,
		}))
		return err
	}
	live := reduceAll(t, agentOrder(), agentEvent(1, ingest.EventAgentRequested, requestAgent("a", subBranch)))
	if err := reopen(live, "a", "x"); err == nil || !strings.Contains(err.Error(), "queued") {
		t.Fatalf("reopen of a queued agent: %v", err)
	}
	stopped := reduceAll(t, live, agentEvent(2, ingest.EventAgentStopped, map[string]any{"order_id": agentOrderID, "agent_id": "a"}))
	if err := reopen(stopped, "a", "x"); err == nil || !strings.Contains(err.Error(), "spawn it again") {
		t.Fatalf("reopen of a stopped agent: %v", err)
	}
	if err := reopen(doneStudent(t), "student-1", " "); err == nil || !strings.Contains(err.Error(), "message") {
		t.Fatalf("reopen without a message: %v", err)
	}

	full := doneStudent(t)
	for i := range state.MaxLiveAgents {
		full = reduceAll(t, full, agentEvent(ingest.EventID(10+i), ingest.EventAgentRequested, requestAgent(fmt.Sprintf("tester-%d", i), map[string]any{"role": "tester", "branch": "sub"})))
	}
	if err := reopen(full, "student-1", "x"); err == nil || !strings.Contains(err.Error(), "live agents") {
		t.Fatalf("reopen past the cap: %v", err)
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

// TestAgentRetryAfterFailureOrStop re-requests an agent that failed or was
// stopped: the same ID is queued again with the new request, keeps its
// earlier sessions, and plans fresh effects.
func TestAgentRetryAfterFailureOrStop(t *testing.T) {
	for _, end := range []ingest.EventType{ingest.EventAgentFailed, ingest.EventAgentStopped} {
		t.Run(string(end), func(t *testing.T) {
			ended := reduceAll(t, agentOrder(),
				agentEvent(1, ingest.EventAgentRequested, requestAgent("a", map[string]any{"branch": "sub"})),
				agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s1", "worktree": "w"}),
				agentEvent(3, end, map[string]any{"order_id": agentOrderID, "agent_id": "a", "error": "exit 1", "reason": "driver stopped it"}),
			)
			next, effects, err := Reduce(ended, agentEvent(4, ingest.EventAgentRequested,
				requestAgent("a", map[string]any{"branch": "sub", "model": "claude-opus-5-5", "brief_path": "brief-2.md"})))
			if err != nil {
				t.Fatalf("retry: %v", err)
			}
			if err := next.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			agent := agentByID(t, next, "a")
			if agent.Status != state.AgentQueued || agent.Model != "claude-opus-5-5" || agent.BriefPath != "brief-2.md" ||
				agent.SessionID != "" || agent.Worktree != "" || len(agent.Attempts) != 1 {
				t.Fatalf("retried agent = %+v, want queued with the new request and its first attempt kept", agent)
			}
			_, firstEffects, err := Reduce(agentOrder(), agentEvent(1, ingest.EventAgentRequested, requestAgent("a", map[string]any{"branch": "sub"})))
			if err != nil {
				t.Fatal(err)
			}
			if len(effects) != 2 || effects[0].Type != EffectAgentWorktree || effects[1].Type != EffectAgentSpawn ||
				effects[0].EffectID == firstEffects[0].EffectID || effects[1].EffectID == firstEffects[1].EffectID {
				t.Fatalf("effects = %+v, want a fresh worktree and spawn, apart from the first request's", effects)
			}

			next = reduceAll(t, next, agentEvent(5, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s2", "worktree": "w"}))
			agent = agentByID(t, next, "a")
			if len(agent.Attempts) != 2 || agent.Attempts[1].AttemptID != "ALE-12-agent-a-1" || agent.Attempts[1].SessionID != "s2" {
				t.Fatalf("attempts = %+v, want a second attempt for session s2", agent.Attempts)
			}
			for _, sid := range []string{"s1", "s2"} {
				if got := next.AgentSessions[sid]; got != (state.AgentRef{OrderID: agentOrderID, AgentID: "a"}) {
					t.Fatalf("agent_sessions[%s] = %+v, want agent a", sid, got)
				}
			}
		})
	}
}

func TestAgentStartedRecordsItsSession(t *testing.T) {
	next := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("a", map[string]any{"allow_markdown": true})),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s-a"}),
	)
	if got := next.AgentSessions["s-a"]; got != (state.AgentRef{OrderID: agentOrderID, AgentID: "a"}) {
		t.Fatalf("agent_sessions[s-a] = %+v", got)
	}
	if !agentByID(t, next, "a").AllowMarkdown {
		t.Fatal("allow_markdown not kept")
	}
}

// TestOrderEndStopsLiveAgents stops every live agent when its order ends,
// whatever ended it; finished agents keep their status.
func TestOrderEndStopsLiveAgents(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("running", subBranch)),
		agentEvent(2, ingest.EventAgentRequested, requestAgent("queued", subBranch)),
		agentEvent(3, ingest.EventAgentRequested, requestAgent("done", subBranch)),
		agentEvent(4, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "running", "session_id": "s-r"}),
		agentEvent(5, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "done", "session_id": "s-d"}),
		agentEvent(6, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "done"}),
	)
	next := reduceAll(t, current, agentEvent(7, ingest.EventOrderCancelled, map[string]any{"order_id": agentOrderID}))
	if err := next.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	want := map[string]state.AgentStatus{"running": state.AgentStopped, "queued": state.AgentStopped, "done": state.AgentDone}
	for id, status := range want {
		if got := agentByID(t, next, id).Status; got != status {
			t.Errorf("agent %s = %q, want %q", id, got, status)
		}
	}
	running := agentByID(t, next, "running")
	if last := running.Attempts[len(running.Attempts)-1]; last.Status != state.AttemptCancelled || last.Reason != "order cancelled" {
		t.Fatalf("running agent's attempt = %+v, want cancelled because the order was", last)
	}
}

// Agent events that arrive after the order finished change nothing and are
// not errors: a session can report after its order was cancelled.
func TestAgentEventsOnAFinishedOrderAreIgnored(t *testing.T) {
	current := reduceAll(t, agentOrder(),
		agentEvent(1, ingest.EventAgentRequested, requestAgent("a", nil)),
		agentEvent(2, ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s-a"}),
		agentEvent(3, ingest.EventOrderCancelled, map[string]any{"order_id": agentOrderID}),
	)
	for _, event := range []ingest.EventType{
		ingest.EventAgentStarted, ingest.EventAgentReported, ingest.EventAgentFinished,
		ingest.EventAgentFailed, ingest.EventAgentStopped, ingest.EventAgentSteered,
	} {
		next, effects, err := Reduce(current, agentEvent(9, event, map[string]any{"order_id": agentOrderID, "agent_id": "a", "session_id": "s-late"}))
		if err != nil || len(effects) != 0 || !reflect.DeepEqual(next.Orders, current.Orders) {
			t.Errorf("%s on a cancelled order: err %v, %d effects, changed %v", event, err, len(effects), !reflect.DeepEqual(next.Orders, current.Orders))
		}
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
