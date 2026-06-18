package loop

import (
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
