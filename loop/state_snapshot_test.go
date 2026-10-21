package loop

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	canonstate "github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func TestStateIncludesBootstrapInFlightInActiveCooks(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	now := time.Date(2026, 3, 3, 5, 35, 0, 0, time.UTC)

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        func() time.Time { return now },
		OrdersFile: filepath.Join(runtimeDir, "orders.json"),
	})

	sess := &mockSession{
		id:     "bootstrap-schedule-123",
		status: "running",
		done:   make(chan struct{}),
	}
	l.bootstrapInFlight = &cookHandle{
		cookIdentity: cookIdentity{
			orderID: scheduleOrderID,
			stage: Stage{
				TaskKey: scheduleOrderID,
				Skill:   "bootstrap",
			},
		},
		session:      sess,
		worktreeName: "bootstrap-schedule",
		worktreePath: projectDir,
		startedAt:    now,
	}
	l.publishState()

	state := l.State()
	if len(state.ActiveCooks) != 1 {
		t.Fatalf("active cooks = %d, want 1", len(state.ActiveCooks))
	}
	got := state.ActiveCooks[0]
	if got.SessionID != "bootstrap-schedule-123" {
		t.Fatalf("session id = %q, want bootstrap-schedule-123", got.SessionID)
	}
	if got.Skill != "bootstrap" {
		t.Fatalf("skill = %q, want bootstrap", got.Skill)
	}
	if got.TaskKey != scheduleOrderID {
		t.Fatalf("task_key = %q, want %q", got.TaskKey, scheduleOrderID)
	}
}

// The server reads orders through State(), so the copy it gets must keep
// each order's delivery: the review page is built from it.
func TestCloneLoopStateKeepsDelivery(t *testing.T) {
	delivery := &canonstate.OrderDeliveryNode{
		Branch:       "polaris/eng-1",
		PRNumber:     7,
		ProofLinks:   []canonstate.ProofLink{{Title: "Demo", URL: "https://x/demo.mp4"}},
		ReviewAction: canonstate.ReviewActionRequest{Action: canonstate.ReviewActionApprove, Round: 1},
	}
	original := LoopState{Projection: projection.SnapshotView{
		Orders: []projection.OrderProjection{{ID: "ENG-1", Status: "in_review", Delivery: delivery}},
	}}

	cloned := cloneLoopState(original)
	got := cloned.Projection.Orders[0].Delivery
	if !reflect.DeepEqual(got, delivery) {
		t.Fatalf("delivery = %+v, want %+v", got, delivery)
	}
	got.ProofLinks[0].URL = "changed"
	if delivery.ProofLinks[0].URL == "changed" {
		t.Fatal("clone shares proof links with the published state")
	}
}

// TestStateKeepsEveryOrdersDriverAndAgents is the live gate's order 7: in
// review, its driver done and its agents finished. State(), which the
// server builds the snapshot from, must carry the driver and every agent,
// whatever their status, or the issue page says "driver not started" and
// "0 total". Every other order field must survive the copy too.
func TestStateKeepsEveryOrdersDriverAndAgents(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	now := time.Date(2026, 12, 1, 9, 54, 0, 0, time.UTC)
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        func() time.Time { return now },
		OrdersFile: filepath.Join(runtimeDir, "orders.json"),
	})
	var agents []canonstate.AgentNode
	for i := range 12 {
		id := fmt.Sprintf("agent-%d", i+1)
		agents = append(agents, canonstate.AgentNode{
			ID: id, Role: "student", Status: canonstate.AgentDone, SessionID: id + "-s1",
			Attempts: []canonstate.AttemptNode{{AttemptID: "a0", SessionID: id + "-s0"}, {AttemptID: "a1", SessionID: id + "-s1"}},
		})
	}
	l.canonical = canonstate.State{Orders: map[string]canonstate.OrderNode{
		"7": {
			OrderID: "7", Title: "Show the zoom", Status: canonstate.OrderInReview, Plan: []string{"drive"},
			Delivery: &canonstate.OrderDeliveryNode{Branch: "polaris/7", PRNumber: 3},
			Driver:   &canonstate.DriverNode{SessionID: "7-driver", Status: canonstate.AgentDone},
			Agents:   agents,
		},
	}}
	l.canonical.Simulators = canonstate.SimulatorPool{Capacity: 2, Leases: []canonstate.SimLease{{LeaseID: "lease-1", OrderID: "7", AgentID: "pilot-1"}}}
	l.canonicalLoaded = true
	l.publishState()

	state := l.State()
	if pool := state.Projection.Simulators; pool.Capacity != 2 || len(pool.Leases) != 1 {
		t.Fatalf("simulators = %+v, want the pool with its lease", pool)
	}
	if len(state.Projection.Orders) != 1 {
		t.Fatalf("orders = %d, want order 7", len(state.Projection.Orders))
	}
	order := state.Projection.Orders[0]
	if order.Driver == nil || order.Driver.Status != canonstate.AgentDone || order.Driver.SessionID != "7-driver" {
		t.Fatalf("order 7 driver = %+v, want the done driver", order.Driver)
	}
	if len(order.Agents) != 12 || len(order.Agents[0].Attempts) != 2 {
		t.Fatalf("order 7 agents = %d (first has %d attempts), want 12 with their attempts", len(order.Agents), len(order.Agents[0].Attempts))
	}

	// Every field, compared whole, and nothing shared with the published
	// state.
	published := l.publishedState.Load().Projection.Orders[0]
	if !reflect.DeepEqual(order, published) {
		t.Fatalf("State() order =\n%+v\nwant the published\n%+v", order, published)
	}
	order.Agents[0].Status = canonstate.AgentFailed
	order.Driver.Status = canonstate.AgentFailed
	again := l.State().Projection.Orders[0]
	if again.Agents[0].Status != canonstate.AgentDone || again.Driver.Status != canonstate.AgentDone {
		t.Fatal("a State() copy shares its driver or agents with the published state")
	}
}
