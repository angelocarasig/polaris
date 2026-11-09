package reducer

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// testProject is the project tag leaseOrder's clones are named with.
const testProject = "abcd1234"

// leaseOrder is agentOrder with simulator capacity 2 and four running
// pilots, p1 to p4, on sub-branches. Its events use IDs 1 to 9.
func leaseOrder(t *testing.T) state.State {
	t.Helper()
	events := []ingest.StateEvent{agentEvent(1, ingest.EventSimCapacitySet, map[string]any{"capacity": 2, "project": testProject})}
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("p%d", i)
		events = append(events,
			agentEvent(ingest.EventID(2*i), ingest.EventAgentRequested, requestAgent(id, map[string]any{"role": "pilot", "branch": "sub"})),
			agentEvent(ingest.EventID(2*i+1), ingest.EventAgentStarted, map[string]any{"order_id": agentOrderID, "agent_id": id, "session_id": "s-" + id}),
		)
	}
	return reduceAll(t, agentOrder(), events...)
}

func simRequest(id ingest.EventID, agentID string) ingest.StateEvent {
	return agentEvent(id, ingest.EventSimRequested, map[string]any{"order_id": agentOrderID, "agent_id": agentID})
}

func simLease(id ingest.EventID, eventType ingest.EventType, leaseID string, extra map[string]any) ingest.StateEvent {
	payload := map[string]any{"lease_id": leaseID}
	for k, v := range extra {
		payload[k] = v
	}
	return agentEvent(id, eventType, payload)
}

// leaseStatuses is each lease's holder and status, in queue order.
func leaseStatuses(s state.State) []string {
	var out []string
	for _, lease := range s.Simulators.Leases {
		holder := lease.AgentID
		if holder == "" {
			holder = lease.TaskKey
		}
		out = append(out, holder+":"+string(lease.Status))
	}
	return out
}

func reduceValid(t *testing.T, current state.State, events ...ingest.StateEvent) state.State {
	t.Helper()
	next := reduceAll(t, current, events...)
	if err := next.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return next
}

// TestSimLeasesHonourTheCapInRequestOrder grants the first two requests a
// clone and queues the rest in the order they came; a release passes the
// slot to the longest waiting request.
func TestSimLeasesHonourTheCapInRequestOrder(t *testing.T) {
	current := reduceValid(t, leaseOrder(t), simRequest(10, "p1"), simRequest(11, "p2"), simRequest(12, "p3"), simRequest(13, "p4"))
	if got, want := leaseStatuses(current), []string{"p1:cloning", "p2:cloning", "p3:waiting", "p4:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases = %v, want %v", got, want)
	}
	p1 := current.Simulators.Leases[0]
	at := simRequest(10, "p1").Timestamp
	want := state.SimLease{
		LeaseID: "sim-10", OrderID: agentOrderID, AgentID: "p1", Project: testProject, Name: "polaris-abcd1234-ALE-12-p1", Status: state.SimCloning,
		RequestedAt: at, GrantedAt: at,
	}
	if !reflect.DeepEqual(p1, want) {
		t.Fatalf("p1 lease = %+v, want %+v", p1, want)
	}

	current = reduceValid(t, current, simLease(14, ingest.EventSimCloned, "sim-10", map[string]any{"udid": "U1"}))
	if got := current.Simulators.Leases[0]; got.Status != state.SimHeld || got.UDID != "U1" {
		t.Fatalf("p1 lease after clone = %+v, want held on U1", got)
	}

	current = reduceValid(t, current, simLease(15, ingest.EventSimReleased, "sim-10", nil))
	if got, want := leaseStatuses(current), []string{"p2:cloning", "p3:cloning", "p4:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases after release = %v, want %v", got, want)
	}

	// A larger capacity grants waiting requests at once.
	current = reduceValid(t, current, agentEvent(16, ingest.EventSimCapacitySet, map[string]any{"capacity": 3, "project": testProject}))
	if got, want := leaseStatuses(current), []string{"p2:cloning", "p3:cloning", "p4:cloning"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases after capacity 3 = %v, want %v", got, want)
	}
}

// TestFreedSimGoesToTheOrderHoldingFewest keeps one order from holding the
// pool: with ALE-12 holding both clones and another ALE-12 request queued
// ahead, the slot ALE-12 frees goes to the other order's waiting request.
func TestFreedSimGoesToTheOrderHoldingFewest(t *testing.T) {
	base := leaseOrder(t)
	drive := stageNode(0, "drive", "", state.StageRunning)
	drive.Attempts = []state.AttemptNode{{AttemptID: "ALE-13-0-attempt-0", SessionID: "s-driver-13", Status: state.AttemptRunning}}
	base.Orders["ALE-13"] = state.OrderNode{
		OrderID: "ALE-13", Status: state.OrderActive, Stages: []state.StageNode{drive},
		Delivery: &state.OrderDeliveryNode{Branch: "ale-13-thermals", BaseSHA: "base"},
	}
	current := reduceValid(t, base,
		agentEvent(10, ingest.EventAgentRequested, requestAgent("q1", map[string]any{"order_id": "ALE-13", "role": "gatherer", "branch": "sub"})),
		agentEvent(11, ingest.EventAgentStarted, map[string]any{"order_id": "ALE-13", "agent_id": "q1", "session_id": "s-q1"}),
		simRequest(12, "p1"), simRequest(13, "p2"), simRequest(14, "p3"),
		agentEvent(15, ingest.EventSimRequested, map[string]any{"order_id": "ALE-13", "agent_id": "q1"}))
	if got, want := leaseStatuses(current), []string{"p1:cloning", "p2:cloning", "p3:waiting", "q1:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases = %v, want %v", got, want)
	}

	current = reduceValid(t, current, simLease(16, ingest.EventSimReleased, "sim-12", nil))
	if got, want := leaseStatuses(current), []string{"p2:cloning", "p3:waiting", "q1:cloning"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases after ALE-12 released one = %v, want ALE-13's q1 granted ahead of ALE-12's older p3: %v", got, want)
	}
	if got := current.Simulators.Leases[2].OrderID; got != "ALE-13" {
		t.Fatalf("granted lease order = %q, want ALE-13", got)
	}
}

// TestExclusiveSimHoldsThePoolAlone gives a measuring profiler the machine
// to itself: its exclusive request waits for every slot to free, nothing is
// granted while it waits (so the pool drains), it is granted alone with a
// slot to spare, and the queue resumes when it releases.
func TestExclusiveSimHoldsThePoolAlone(t *testing.T) {
	exclusive := func(id ingest.EventID, agentID string) ingest.StateEvent {
		return agentEvent(id, ingest.EventSimRequested, map[string]any{"order_id": agentOrderID, "agent_id": agentID, "exclusive": true})
	}
	current := reduceValid(t, leaseOrder(t), simRequest(10, "p1"), exclusive(11, "p2"), simRequest(12, "p3"))
	if got, want := leaseStatuses(current), []string{"p1:cloning", "p2:waiting", "p3:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases = %v, want p3 held back behind the waiting exclusive p2 though a slot is free: %v", got, want)
	}

	current = reduceValid(t, current, simLease(13, ingest.EventSimReleased, "sim-10", nil))
	if got, want := leaseStatuses(current), []string{"p2:cloning", "p3:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases after p1 released = %v, want the exclusive p2 alone: %v", got, want)
	}
	if !current.Simulators.Leases[0].Exclusive {
		t.Fatal("p2's lease lost its exclusive mark")
	}

	current = reduceValid(t, current, simRequest(14, "p4"))
	if got, want := leaseStatuses(current), []string{"p2:cloning", "p3:waiting", "p4:waiting"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases while p2 measures = %v, want nothing else granted: %v", got, want)
	}

	current = reduceValid(t, current, simLease(15, ingest.EventSimReleased, "sim-11", nil))
	if got, want := leaseStatuses(current), []string{"p3:cloning", "p4:cloning"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases after the exclusive release = %v, want the queue resumed: %v", got, want)
	}
}

// TestSimRequestIsIdempotentPerHolder answers a repeat request with the
// holder's lease; only a failed lease is replaced by a new request.
func TestSimRequestIsIdempotentPerHolder(t *testing.T) {
	current := reduceValid(t, leaseOrder(t), simRequest(10, "p1"))
	next, _, err := Reduce(current, simRequest(11, "p1"))
	if err != nil || !reflect.DeepEqual(next.Simulators, current.Simulators) {
		t.Fatalf("repeat request: err %v, leases %v; want no change", err, leaseStatuses(next))
	}

	failed := reduceValid(t, current, simLease(12, ingest.EventSimCloneFailed, "sim-10", map[string]any{"error": "only 12 GB free"}))
	if got := failed.Simulators.Leases[0]; got.Status != state.SimFailed || got.Error != "only 12 GB free" {
		t.Fatalf("failed lease = %+v", got)
	}
	retried := reduceValid(t, failed, simRequest(13, "p1"))
	if got := retried.Simulators.Leases; len(got) != 1 || got[0].LeaseID != "sim-13" || got[0].Status != state.SimCloning {
		t.Fatalf("leases after retry = %+v, want one new cloning lease", got)
	}
}

// TestFailedCloneFreesItsSlot passes the slot of a failed clone to the next
// waiting request, and ignores a late clone result for a lease that is no
// longer cloning.
func TestFailedCloneFreesItsSlot(t *testing.T) {
	current := reduceValid(t, leaseOrder(t), simRequest(10, "p1"), simRequest(11, "p2"), simRequest(12, "p3"))
	current = reduceValid(t, current, simLease(13, ingest.EventSimCloneFailed, "sim-10", map[string]any{"error": "clone failed"}))
	if got, want := leaseStatuses(current), []string{"p1:failed", "p2:cloning", "p3:cloning"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases = %v, want %v", got, want)
	}
	for _, event := range []ingest.StateEvent{
		simLease(14, ingest.EventSimCloned, "sim-10", map[string]any{"udid": "late"}),
		simLease(15, ingest.EventSimCloned, "sim-99", map[string]any{"udid": "U9"}),
		simLease(16, ingest.EventSimReleased, "sim-99", nil),
	} {
		next, _, err := Reduce(current, event)
		if err != nil || !reflect.DeepEqual(next.Simulators, current.Simulators) {
			t.Fatalf("%s event %d: err %v, leases %v; want no change", event.Type, event.ID, err, leaseStatuses(next))
		}
	}
}

// TestSimLeasesAreReclaimedWhenTheirHolderEnds drops the lease of an agent
// that ends however it ends, a restart included, and of a stage that stops
// running, and every lease of an order that ends; each freed slot goes to
// the next waiting request.
func TestSimLeasesAreReclaimedWhenTheirHolderEnds(t *testing.T) {
	queued := reduceValid(t, leaseOrder(t), simRequest(10, "p1"), simRequest(11, "p2"), simRequest(12, "p3"))
	tests := []struct {
		name  string
		event ingest.StateEvent
		want  []string
	}{
		{"agent finished", agentEvent(20, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "p1"}),
			[]string{"p2:cloning", "p3:cloning"}},
		{"agent stopped", agentEvent(20, ingest.EventAgentStopped, map[string]any{"order_id": agentOrderID, "agent_id": "p2"}),
			[]string{"p1:cloning", "p3:cloning"}},
		{"agent failed by a restart", agentEvent(20, ingest.EventAgentFailed, map[string]any{
			"order_id": agentOrderID, "agent_id": "p3", "error": "a restart of polaris ended the agent's session"}),
			[]string{"p1:cloning", "p2:cloning"}},
		{"order cancelled", agentEvent(20, ingest.EventOrderCancelled, map[string]any{"order_id": agentOrderID}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := reduceValid(t, queued, tt.event)
			if got := leaseStatuses(next); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("leases = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("stage completed", func(t *testing.T) {
		current := reduceValid(t, leaseOrder(t),
			agentEvent(10, ingest.EventSimRequested, map[string]any{"order_id": agentOrderID, "task_key": "drive"}))
		if got := current.Simulators.Leases[0]; got.TaskKey != "drive" || got.Name != "polaris-abcd1234-ALE-12-drive" {
			t.Fatalf("stage lease = %+v", got)
		}
		next := reduceValid(t, current, agentEvent(11, ingest.EventStageCompleted, map[string]any{
			"order_id": agentOrderID, "stage_index": 0, "attempt_id": agentOrderID + "-0-attempt-0", "session_id": "s-driver",
		}))
		if got := leaseStatuses(next); len(got) != 0 {
			t.Fatalf("leases = %v, want the stage's lease reclaimed", got)
		}
	})
}

// TestLostCloneFailsItsLease fails a held lease whose clone is gone,
// freeing its slot for the next waiting lease; a lease not held ignores it.
func TestLostCloneFailsItsLease(t *testing.T) {
	current := reduceValid(t, leaseOrder(t),
		agentEvent(1, ingest.EventSimCapacitySet, map[string]any{"capacity": 1, "project": testProject}),
		simRequest(10, "p1"), simRequest(11, "p2"),
		simLease(12, ingest.EventSimCloned, "sim-10", map[string]any{"udid": "U1"}),
	)
	next, _, err := Reduce(current, simLease(13, ingest.EventSimLost, "sim-11", map[string]any{"error": "gone"}))
	if err != nil || !reflect.DeepEqual(next.Simulators, current.Simulators) {
		t.Fatalf("sim_lost for a waiting lease: err %v, leases %v; want no change", err, leaseStatuses(next))
	}
	lost := reduceValid(t, current, simLease(13, ingest.EventSimLost, "sim-10", map[string]any{"error": "clone deleted outside polaris"}))
	if got, want := leaseStatuses(lost), []string{"p1:failed", "p2:cloning"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("leases = %v, want %v", got, want)
	}
	if got := lost.Simulators.Leases[0]; got.Error != "clone deleted outside polaris" || got.UDID != "" {
		t.Fatalf("lost lease = %+v, want the error and no udid", got)
	}
}

// TestALeaseKeepsTheProjectItWasNamedFor keeps a lease's name when the
// project tag changes, as when the project folder moves; leases requested
// after are named for the new tag.
func TestALeaseKeepsTheProjectItWasNamedFor(t *testing.T) {
	moved := reduceValid(t, leaseOrder(t),
		simRequest(10, "p1"),
		agentEvent(11, ingest.EventSimCapacitySet, map[string]any{"capacity": 2, "project": "ffff0000"}),
		simRequest(12, "p2"),
	)
	if got := []string{moved.Simulators.Leases[0].Name, moved.Simulators.Leases[1].Name}; !reflect.DeepEqual(got, []string{
		"polaris-abcd1234-ALE-12-p1", "polaris-ffff0000-ALE-12-p2",
	}) {
		t.Fatalf("names = %q", got)
	}
}

// TestSimRequestWithoutAProjectIsRefused refuses a lease before the loop has
// recorded the project's tag: its clone could not be told apart.
func TestSimRequestWithoutAProjectIsRefused(t *testing.T) {
	current := leaseOrder(t)
	current.Simulators.Project = ""
	if _, _, err := Reduce(current, simRequest(10, "p1")); err == nil || !strings.Contains(err.Error(), "project") {
		t.Fatalf("err = %v, want a refusal for the missing project tag", err)
	}
}

func TestSimRequestRefusals(t *testing.T) {
	current := reduceValid(t, leaseOrder(t), agentEvent(10, ingest.EventAgentFinished, map[string]any{"order_id": agentOrderID, "agent_id": "p4"}))
	tests := []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{"unknown order", map[string]any{"order_id": "ALE-99", "agent_id": "p1"}, `order "ALE-99" not found`},
		{"unknown agent", map[string]any{"order_id": agentOrderID, "agent_id": "ghost"}, `agent "ghost" not found in order "ALE-12"`},
		{"finished agent", map[string]any{"order_id": agentOrderID, "agent_id": "p4"}, `agent "p4" is done`},
		{"stage not running", map[string]any{"order_id": agentOrderID, "task_key": "verify-ios"}, `order "ALE-12" has no running stage "verify-ios"`},
		{"no holder", map[string]any{"order_id": agentOrderID}, "names neither an agent nor a stage"},
		{"two holders", map[string]any{"order_id": agentOrderID, "agent_id": "p1", "task_key": "drive"}, "names both an agent and a stage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Reduce(current, agentEvent(11, ingest.EventSimRequested, tt.payload))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
