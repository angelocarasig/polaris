package loop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
)

// seedCanonicalState replaces l's canonical state with the one-time import of
// orders, as a loop starting without state.snapshot.json would.
func seedCanonicalState(l *Loop, orders OrdersFile) {
	l.canonical = synthesizeCanonicalState(orders, nil, state.RunMode(l.config.Mode), time.Now().UTC(), l.registry)
	l.canonicalLoaded = true
}

func TestLegacyOrdersViewSkipsTerminalOrdersAndSortsBySequence(t *testing.T) {
	s := state.State{Orders: map[string]state.OrderNode{
		"b": {OrderID: "b", Sequence: 1, Status: state.OrderActive},
		"a": {OrderID: "a", Sequence: 1, Status: state.OrderFailed},
		"z": {OrderID: "z", Sequence: 0, Status: state.OrderInReview},
		"c": {OrderID: "c", Sequence: 2, Status: state.OrderCompleted},
		"d": {OrderID: "d", Sequence: 3, Status: state.OrderCancelled},
	}}

	got := legacyOrdersView(s).Orders

	want := []struct {
		id     string
		status orderx.OrderStatus
	}{
		{"z", orderx.OrderStatusInReview},
		{"a", OrderStatusFailed},
		{"b", OrderStatusActive},
	}
	if len(got) != len(want) {
		t.Fatalf("orders = %+v, want %d orders", got, len(want))
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Status != w.status {
			t.Errorf("orders[%d] = %s/%s, want %s/%s", i, got[i].ID, got[i].Status, w.id, w.status)
		}
	}
}

func TestLegacyStageFromNodeMapsStatusAndFields(t *testing.T) {
	tests := []struct {
		status state.StageLifecycleStatus
		want   orderx.StageStatus
	}{
		{state.StagePending, StageStatusPending},
		{state.StageDispatching, StageStatusActive},
		{state.StageRunning, StageStatusActive},
		{state.StageReview, StageStatusActive},
		{state.StageMerging, StageStatusMerging},
		{state.StageCompleted, StageStatusCompleted},
		{state.StageFailed, StageStatusFailed},
		{state.StageCancelled, StageStatusCancelled},
		{state.StageSkipped, StageStatusCancelled},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			node := state.StageNode{
				TaskKey:     "execute",
				Prompt:      "do it",
				Skill:       "execute",
				Provider:    "claude",
				Model:       "claude-opus-5-5",
				Runtime:     "process",
				Status:      tt.status,
				Extra:       map[string]json.RawMessage{"k": json.RawMessage(`"v"`)},
				ExtraPrompt: "more",
				Kind:        state.StageKindLand,
			}
			got := legacyStageFromNode(node)
			if got.Status != tt.want {
				t.Fatalf("status = %q, want %q", got.Status, tt.want)
			}
			if got.TaskKey != "execute" || got.Prompt != "do it" || got.Skill != "execute" ||
				got.Provider != "claude" || got.Model != "claude-opus-5-5" || got.Runtime != "process" ||
				got.ExtraPrompt != "more" || string(got.Extra["k"]) != `"v"` {
				t.Fatalf("stage = %+v, fields not copied", got)
			}
			node.Extra["k"] = json.RawMessage(`"changed"`)
			if string(got.Extra["k"]) != `"v"` {
				t.Fatal("legacy stage shares Extra with the canonical node")
			}
		})
	}
}

// An order audit that runs while the cycle is spawning (spawnCook can rebuild
// the registry) removes an order that was already planned. The removed
// order's candidate is skipped instead of failing the cycle or starting a
// cook for an order canonical state no longer has.
func TestCycleSkipsCandidateRemovedByAuditMidSpawn(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{
		testOrder("a-execute", "execute", "execute", "claude", "claude-opus-5-5"),
		testOrder("b-review", "review", "review", "claude", "claude-opus-5-5"),
	}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Concurrency.MaxConcurrency = 2
	cfg.Runtime.Process.MaxConcurrent = 2
	rt := newMockRuntime()
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   &fakeWorktree{},
		Adapter:    &fakeAdapterRunner{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	// The first dispatch drops the review skill from the registry and audits
	// orders, as a registry rebuild during spawnCook would.
	audited := false
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		if !audited {
			audited = true
			l.registry = taskreg.NewFromSkills([]skill.SkillMeta{
				{Name: "schedule", Path: "/skills/schedule", Frontmatter: skill.Frontmatter{Schedule: "When queue is empty"}},
				{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "When a planned item is ready"}},
			})
			l.auditOrders()
		}
		return &mockSession{id: req.Name + "-id", status: "running", done: make(chan struct{})}, nil
	}

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("Cycle: %v", err)
	}
	if !audited {
		t.Fatal("expected the first dispatch to run the audit")
	}
	if _, ok := l.canonical.Orders["b-review"]; ok {
		t.Fatal("expected audit to remove b-review from canonical state")
	}
	if got := len(rt.calls); got != 1 {
		t.Fatalf("dispatch calls = %d, want 1 (only a-execute)", got)
	}
	if _, ok := l.cooks.activeCooksByOrder["b-review"]; ok {
		t.Fatal("expected no cook for the audited-away order")
	}
	if _, ok := l.cooks.activeCooksByOrder["a-execute"]; !ok {
		t.Fatal("expected a cook for a-execute")
	}
}
