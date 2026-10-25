package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	canonstate "github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func TestReconcileFailedOrdersArchivesAndSummarizes(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "schedule",
				Title:  "scheduling tasks",
				Status: OrderStatusActive,
				Stages: []Stage{{TaskKey: "schedule", Status: StageStatusPending}},
			},
			{
				ID:     "abc-123",
				Title:  "fix auth bug",
				Status: OrderStatusFailed,
				Stages: []Stage{
					{TaskKey: "execute", Status: StageStatusFailed},
					{TaskKey: "quality", Status: StageStatusPending},
				},
			},
			{
				ID:     "def-456",
				Title:  "add logging",
				Status: OrderStatusActive,
				Stages: []Stage{{TaskKey: "execute", Status: StageStatusActive}},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("ensureCanonicalLoaded: %v", err)
	}
	if err := l.reconcileFailedOrders(); err != nil {
		t.Fatalf("reconcileFailedOrders: %v", err)
	}

	// Failed order should be removed from orders.json.
	updated, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	for _, o := range updated.Orders {
		if o.ID == "abc-123" {
			t.Fatal("failed order abc-123 should have been removed from orders.json")
		}
	}
	if len(updated.Orders) != 2 {
		t.Fatalf("expected 2 orders remaining, got %d", len(updated.Orders))
	}

	// Reconciled failures should be populated.
	if len(l.reconciledFailures) != 1 {
		t.Fatalf("expected 1 reconciled failure, got %d", len(l.reconciledFailures))
	}
	f := l.reconciledFailures[0]
	if f.OrderID != "abc-123" {
		t.Fatalf("failure OrderID = %q, want %q", f.OrderID, "abc-123")
	}
	if f.Title != "fix auth bug" {
		t.Fatalf("failure Title = %q, want %q", f.Title, "fix auth bug")
	}
	if f.TaskKey != "execute" {
		t.Fatalf("failure TaskKey = %q, want %q", f.TaskKey, "execute")
	}
}

// TestReconcileFailedOrdersKeepsDeliveryWork keeps a failed order with a
// branch or only a PR, by the one rule for delivery work: it resumes
// through requeue, so it is neither archived nor summarized as a failure
// for the scheduler.
func TestReconcileFailedOrdersKeepsDeliveryWork(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatal(err)
	}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{}, Tracker: &fakeTracker{}, Mise: &fakeMise{}, Monitor: fakeMonitor{},
		Registry: testLoopRegistry(), Now: time.Now, OrdersFile: ordersPath,
	})
	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatal(err)
	}
	failed := []canonstate.StageNode{{TaskKey: "execute", Status: canonstate.StageFailed}}
	l.canonical.Orders = map[string]canonstate.OrderNode{
		"branch":  {OrderID: "branch", Status: canonstate.OrderFailed, Stages: failed, Delivery: &canonstate.OrderDeliveryNode{Branch: "polaris/branch"}},
		"pr-only": {OrderID: "pr-only", Status: canonstate.OrderFailed, Stages: failed, Delivery: &canonstate.OrderDeliveryNode{PRNumber: 5}},
	}
	if err := l.reconcileFailedOrders(); err != nil {
		t.Fatalf("reconcileFailedOrders: %v", err)
	}
	for _, id := range []string{"branch", "pr-only"} {
		if _, ok := l.canonical.Orders[id]; !ok {
			t.Fatalf("archived %s, a failed order with delivery work", id)
		}
	}
	if len(l.reconciledFailures) != 0 {
		t.Fatalf("reconciled failures = %+v, want none", l.reconciledFailures)
	}
}

func TestReconcileFailedOrdersSkipsScheduleOrder(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "schedule",
				Title:  "scheduling tasks",
				Status: OrderStatusFailed,
				Stages: []Stage{{TaskKey: "schedule", Status: StageStatusFailed}},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("ensureCanonicalLoaded: %v", err)
	}
	if err := l.reconcileFailedOrders(); err != nil {
		t.Fatalf("reconcileFailedOrders: %v", err)
	}

	// Schedule order should not be archived.
	updated, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(updated.Orders) != 1 {
		t.Fatalf("expected 1 order remaining, got %d", len(updated.Orders))
	}
	if len(l.reconciledFailures) != 0 {
		t.Fatalf("expected 0 reconciled failures, got %d", len(l.reconciledFailures))
	}
}

func TestReconcileFailedOrdersNoopWhenNoFailures(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "active-order",
				Title:  "doing stuff",
				Status: OrderStatusActive,
				Stages: []Stage{{TaskKey: "execute", Status: StageStatusPending}},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("ensureCanonicalLoaded: %v", err)
	}
	if err := l.reconcileFailedOrders(); err != nil {
		t.Fatalf("reconcileFailedOrders: %v", err)
	}

	if len(l.reconciledFailures) != 0 {
		t.Fatalf("expected 0 reconciled failures, got %d", len(l.reconciledFailures))
	}
}

func TestFullReconcileArchivesFailedOrders(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "schedule",
				Title:  "scheduling tasks",
				Status: OrderStatusActive,
				Stages: []Stage{{TaskKey: "schedule", Skill: "schedule", Status: StageStatusPending}},
			},
			{
				ID:     "failed-order",
				Title:  "broken thing",
				Status: OrderStatusFailed,
				Stages: []Stage{{TaskKey: "execute", Status: StageStatusFailed}},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	l := New(projectDir, "polaris", cfg, Dependencies{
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
	if err := l.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	// Failed order should be removed after full reconcile.
	updated, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	for _, o := range updated.Orders {
		if o.ID == "failed-order" {
			t.Fatal("failed order should have been removed by reconcile()")
		}
	}

	// Summaries should be stored for the scheduler.
	if len(l.reconciledFailures) != 1 {
		t.Fatalf("expected 1 reconciled failure, got %d", len(l.reconciledFailures))
	}
	if l.reconciledFailures[0].OrderID != "failed-order" {
		t.Fatalf("failure OrderID = %q, want %q", l.reconciledFailures[0].OrderID, "failed-order")
	}
}

func TestExtraString(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]json.RawMessage
		key   string
		want  string
	}{
		{"nil map", nil, "key", ""},
		{"missing key", map[string]json.RawMessage{"other": json.RawMessage(`"val"`)}, "key", ""},
		{"present", map[string]json.RawMessage{"key": json.RawMessage(`"hello"`)}, "key", "hello"},
		{"invalid json", map[string]json.RawMessage{"key": json.RawMessage(`not-json`)}, "key", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extraString(tt.extra, tt.key)
			if got != tt.want {
				t.Errorf("extraString() = %q, want %q", got, tt.want)
			}
		})
	}
}
