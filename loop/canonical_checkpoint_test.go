package loop

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
)

func TestLoadOrBootstrapCanonicalFromLegacyState(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	ordersPath := filepath.Join(runtimeDir, "orders.json")
	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "42",
				Status: OrderStatusActive,
				Stages: []Stage{
					{TaskKey: "execute", Skill: "execute", Runtime: "process", Status: StageStatusActive},
					{TaskKey: "reflect", Skill: "reflect", Runtime: "process", Status: StageStatusPending},
				},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "pending-review.json"), []byte(`{
  "items": [
    {
      "order_id": "42",
      "stage_index": 0,
      "task_key": "execute",
      "worktree_name": "42-0-execute",
      "session_id": "sess-42"
    }
  ]
}`), 0o644); err != nil {
		t.Fatalf("write pending review: %v", err)
	}

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("loadOrBootstrapCanonical: %v", err)
	}

	order := l.canonical.Orders["42"]
	if order.OrderID != "42" {
		t.Fatalf("bootstrapped order id = %q, want 42", order.OrderID)
	}
	if got := order.Stages[0].Status; got != state.StageReview {
		t.Fatalf("stage 0 status = %q, want %q", got, state.StageReview)
	}
	if len(order.Stages[0].Attempts) != 1 || order.Stages[0].Attempts[0].SessionID != "sess-42" {
		t.Fatalf("review attempt metadata missing: %+v", order.Stages[0].Attempts)
	}

	snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if _, ok := snapshot.State.Orders["42"]; !ok {
		t.Fatalf("snapshot missing bootstrapped order: %+v", snapshot.State.Orders)
	}
}

func TestLoadCanonicalSnapshotRestoresEventCounter(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	snapshotPath := filepath.Join(runtimeDir, "state.snapshot.json")
	snapshot := reducer.DurableSnapshot{
		State: state.State{
			Orders:        map[string]state.OrderNode{},
			Mode:          state.RunModeAuto,
			SchemaVersion: statever.Current,
			LastEventID:   "7",
		},
		GeneratedAt: time.Now().UTC(),
	}
	if err := reducer.WriteSnapshotAtomic(snapshotPath, snapshot); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	loaded, err := l.loadCanonicalSnapshot()
	if err != nil {
		t.Fatalf("loadCanonicalSnapshot: %v", err)
	}
	if !loaded {
		t.Fatal("expected canonical snapshot to load")
	}

	l.emitEvent(ingest.EventModeChanged, map[string]any{"mode": string(state.RunModeManual)})
	if got := l.canonical.LastEventID; got != "8" {
		t.Fatalf("last event id after restore = %q, want 8", got)
	}

	restored, err := reducer.ReadSnapshot(snapshotPath)
	if err != nil {
		t.Fatalf("read restored snapshot: %v", err)
	}
	if restored.State.LastEventID != "8" {
		t.Fatalf("snapshot last event id = %q, want 8", restored.State.LastEventID)
	}
}

// newCheckpointTestLoop returns a loop over projectDir with fake dependencies.
func newCheckpointTestLoop(projectDir, ordersPath string) *Loop {
	return New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
}

// assertRetiredMergeFailed checks that the order's first stage, left in the
// removed merging status, failed with the requeue hint and failed its order.
func assertRetiredMergeFailed(t *testing.T, s state.State, orderID string) {
	t.Helper()
	order := s.Orders[orderID]
	if order.Status != state.OrderFailed {
		t.Fatalf("order status = %q, want failed", order.Status)
	}
	stage := order.Stages[0]
	if stage.Status != state.StageFailed {
		t.Fatalf("stage status = %q, want failed", stage.Status)
	}
	if n := len(stage.Attempts); n == 0 || stage.Attempts[n-1].Status != state.AttemptFailed || stage.Attempts[n-1].Error != retiredMergeError {
		t.Fatalf("attempts = %+v, want the last one failed with %q", stage.Attempts, retiredMergeError)
	}
	if got := order.Stages[1].Status; got != state.StagePending {
		t.Fatalf("later stage status = %q, want pending", got)
	}
}

func TestLoadCanonicalSnapshotFailsRetiredMergingStage(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	// A snapshot written before the local merge was removed: the stage is
	// merging and carries its merge recovery record.
	snapshotPath := filepath.Join(runtimeDir, "state.snapshot.json")
	raw := `{"state":{"orders":{"42":{"order_id":"42","status":"active","stages":[` +
		`{"stage_index":0,"task_key":"execute","status":"merging","merge":{"worktree_name":"42-0-execute","mode":"local"},` +
		`"attempts":[{"attempt_id":"a1","session_id":"s1","status":"completed","worktree_name":"42-0-execute"}]},` +
		`{"stage_index":1,"task_key":"reflect","status":"pending","attempts":null}]}},` +
		`"mode":"auto","schema_version":` + strconv.Itoa(int(statever.Current)) + `,"last_event_id":"7"},"effect_ledger":[]}`
	if err := os.WriteFile(snapshotPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	l := newCheckpointTestLoop(projectDir, "")
	loaded, err := l.loadCanonicalSnapshot()
	if err != nil {
		t.Fatalf("loadCanonicalSnapshot: %v", err)
	}
	if !loaded {
		t.Fatal("expected canonical snapshot to load")
	}
	assertRetiredMergeFailed(t, l.canonical, "42")
	if err := l.canonical.Validate(); err != nil {
		t.Fatalf("loaded state invalid: %v", err)
	}

	persisted, err := reducer.ReadSnapshot(snapshotPath)
	if err != nil {
		t.Fatalf("read persisted snapshot: %v", err)
	}
	assertRetiredMergeFailed(t, persisted.State, "42")
}

func TestBootstrapCanonicalFailsRetiredMergingStage(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	raw := `{"orders":[{"id":"42","status":"active","stages":[` +
		`{"task_key":"execute","skill":"execute","provider":"claude","model":"m","status":"merging","extra":{"merge_worktree":"42-0-execute"}},` +
		`{"task_key":"reflect","skill":"reflect","provider":"claude","model":"m","status":"pending"}]}]}`
	if err := os.WriteFile(ordersPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	l := newCheckpointTestLoop(projectDir, ordersPath)
	if err := l.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("loadOrBootstrapCanonical: %v", err)
	}
	assertRetiredMergeFailed(t, l.canonical, "42")
}

func TestCycleUsesInMemoryOrdersWithoutReload(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("seed empty orders: %v", err)
	}

	rt := newMockRuntime()
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise: &fakeMise{
			brief: mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "task", State: tracker.IssueTodo}}},
		},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})

	seedCanonicalState(l, OrdersFile{
		Orders: []Order{
			{
				ID:     "memory-1",
				Status: OrderStatusActive,
				Stages: []Stage{{TaskKey: "execute", Skill: "execute", Runtime: "process", Status: StageStatusPending}},
			},
		},
	})

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(rt.calls) != 1 || rt.calls[0].Name == "" {
		t.Fatalf("expected in-memory order dispatch, got %+v", rt.calls)
	}
}
