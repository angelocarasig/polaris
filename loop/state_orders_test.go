package loop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// orders.json is a projection only. Junk written to it mid-run never reaches
// canonical state, and the next projection write replaces it.
func TestJunkOrdersJSONMidRunLeavesCanonicalUnchanged(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{
		testOrder("real", "execute", "execute", "claude", "claude-opus-5-5"),
	}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	rt := newMockRuntime()
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   &fakeWorktree{},
		Adapter:    &fakeAdapterRunner{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle 1: %v", err)
	}
	if len(rt.calls) != 1 {
		t.Fatalf("cycle 1 dispatch calls = %d, want 1", len(rt.calls))
	}
	before := l.canonical.Clone()

	cases := map[string]string{
		"unparseable": "{not json",
		"foreign orders": `{"orders":[{"id":"ghost","status":"active","stages":[` +
			`{"task_key":"execute","skill":"execute","provider":"claude","model":"claude-opus-5-5","status":"pending"}]}]}`,
	}
	for name, junk := range cases {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(ordersPath, []byte(junk), 0o644); err != nil {
				t.Fatalf("write junk orders.json: %v", err)
			}
			if err := l.Cycle(context.Background()); err != nil {
				t.Fatalf("cycle: %v", err)
			}
			if !reflect.DeepEqual(l.canonical.Orders, before.Orders) {
				t.Fatalf("canonical orders changed after junk orders.json\ngot:  %+v\nwant: %+v", l.canonical.Orders, before.Orders)
			}
			if len(rt.calls) != 1 {
				t.Fatalf("dispatch calls = %d, want 1 (no cook for the junk order)", len(rt.calls))
			}
			onDisk, err := readOrders(ordersPath)
			if err != nil {
				t.Fatalf("orders.json not rewritten by the projection: %v", err)
			}
			if want := legacyOrdersView(l.canonical).Orders; !reflect.DeepEqual(onDisk.Orders, want) {
				t.Fatalf("orders.json = %+v, want the projection of canonical state %+v", onDisk.Orders, want)
			}
		})
	}
}

// With state.snapshot.json present, a restart ignores orders.json entirely.
func TestRestartWithSnapshotIgnoresOrdersJSON(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{
		testOrder("real", "execute", "execute", "claude", "claude-opus-5-5"),
	}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	newLoop := func() *Loop {
		return New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
			Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
			Worktree:   &fakeWorktree{},
			Adapter:    &fakeAdapterRunner{},
			Mise:       &fakeMise{},
			Monitor:    fakeMonitor{},
			Registry:   testLoopRegistry(),
			Now:        time.Now,
			OrdersFile: ordersPath,
		})
	}
	first := newLoop()
	if err := first.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if err := os.WriteFile(ordersPath, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write junk orders.json: %v", err)
	}

	restarted := newLoop()
	if err := restarted.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("restart with junk orders.json: %v", err)
	}
	if !reflect.DeepEqual(restarted.canonical.Orders, first.canonical.Orders) {
		t.Fatalf("restarted canonical orders = %+v, want the snapshot's %+v", restarted.canonical.Orders, first.canonical.Orders)
	}
}

func TestFlushStateWritesStateMarker(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 3, 3, 10, 0, 0, 0, time.UTC)

	l := &Loop{
		runtimeDir: dir,
		deps: Dependencies{
			OrdersFile: filepath.Join(dir, "orders.json"),
			Now:        func() time.Time { return now },
		},
		cooks: cookTracker{pendingReview: map[string]*pendingReviewCook{}},
	}
	l.canonical = synthesizeCanonicalState(OrdersFile{Orders: []Order{
		makeOrder("1", OrderStatusActive, []Stage{makeStage(StageStatusPending)}),
	}}, nil, state.RunModeSupervised, now, l.registry)
	l.canonicalLoaded = true

	if err := l.flushState(); err != nil {
		t.Fatalf("flushState: %v", err)
	}

	marker, err := statever.Read(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("read state marker: %v", err)
	}
	if marker.SchemaVersion != statever.Current {
		t.Fatalf("schema version = %d, want %d", marker.SchemaVersion, statever.Current)
	}
	if !marker.GeneratedAt.Equal(now) {
		t.Fatalf("generated_at = %v, want %v", marker.GeneratedAt, now)
	}
}
