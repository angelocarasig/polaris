package loop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// --- New Phase 6 Tests ---

func TestControlEnqueueCreatesSingleStageOrder(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	cmd := ControlCommand{
		Action:   "enqueue",
		OrderID:  "task-1",
		Prompt:   "Fix the login bug",
		TaskKey:  "execute",
		Provider: "claude",
		Model:    "claude-opus-5-5",
		Skill:    "execute",
	}
	if err := l.controlEnqueue(cmd); err != nil {
		t.Fatalf("controlEnqueue: %v", err)
	}

	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(orders.Orders) != 1 {
		t.Fatalf("orders count = %d, want 1", len(orders.Orders))
	}
	o := orders.Orders[0]
	if o.ID != "task-1" {
		t.Fatalf("order ID = %q, want task-1", o.ID)
	}
	if o.Status != OrderStatusActive {
		t.Fatalf("order status = %q, want %q", o.Status, OrderStatusActive)
	}
	if len(o.Stages) != 1 {
		t.Fatalf("stages count = %d, want 1", len(o.Stages))
	}
	s := o.Stages[0]
	if s.Status != StageStatusPending {
		t.Fatalf("stage status = %q, want %q", s.Status, StageStatusPending)
	}
	if s.Prompt != "Fix the login bug" {
		t.Fatalf("stage prompt = %q, want 'Fix the login bug'", s.Prompt)
	}
	if s.TaskKey != "execute" {
		t.Fatalf("stage task_key = %q, want execute", s.TaskKey)
	}
}

func TestControlEditItemModifiesStageFields(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{{
		ID: "42", Title: "test", Status: OrderStatusActive,
		Stages: []Stage{{TaskKey: "execute", Prompt: "old prompt", Provider: "claude", Model: "old-model", Skill: "old-skill", Status: StageStatusPending}},
	}}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	cmd := ControlCommand{
		Action:   "edit-item",
		OrderID:  "42",
		Prompt:   "new prompt",
		TaskKey:  "quality",
		Provider: "codex",
		Model:    "gpt-5.4",
		Skill:    "new-skill",
	}
	if err := l.controlEditItem(cmd); err != nil {
		t.Fatalf("controlEditItem: %v", err)
	}

	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(orders.Orders) != 1 {
		t.Fatalf("orders count = %d, want 1", len(orders.Orders))
	}
	s := orders.Orders[0].Stages[0]
	if s.Prompt != "new prompt" {
		t.Fatalf("prompt = %q, want 'new prompt'", s.Prompt)
	}
	if s.TaskKey != "quality" {
		t.Fatalf("task_key = %q, want quality", s.TaskKey)
	}
	if s.Provider != "codex" {
		t.Fatalf("provider = %q, want codex", s.Provider)
	}
	if s.Model != "gpt-5.4" {
		t.Fatalf("model = %q, want gpt-5.4", s.Model)
	}
	if s.Skill != "new-skill" {
		t.Fatalf("skill = %q, want new-skill", s.Skill)
	}
}

func TestControlReorderChangesOrderPosition(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{
		{ID: "a", Status: OrderStatusActive, Stages: []Stage{{TaskKey: "execute", Status: StageStatusPending}}},
		{ID: "b", Status: OrderStatusActive, Stages: []Stage{{TaskKey: "execute", Status: StageStatusPending}}},
		{ID: "c", Status: OrderStatusActive, Stages: []Stage{{TaskKey: "execute", Status: StageStatusPending}}},
	}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// Move "c" to position 0.
	cmd := ControlCommand{Action: "reorder", OrderID: "c", Value: "0"}
	if err := l.controlReorder(cmd); err != nil {
		t.Fatalf("controlReorder: %v", err)
	}

	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(orders.Orders) != 3 {
		t.Fatalf("orders count = %d, want 3", len(orders.Orders))
	}
	ids := make([]string, len(orders.Orders))
	for i, o := range orders.Orders {
		ids[i] = o.ID
	}
	expected := "c,a,b"
	got := strings.Join(ids, ",")
	if got != expected {
		t.Fatalf("order after reorder = %q, want %q", got, expected)
	}
}

func TestControlSkipCancelsRemainingStages(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{{
		ID: "42", Title: "test", Status: OrderStatusActive,
		Stages: []Stage{
			{TaskKey: "execute", Status: StageStatusCompleted},
			{TaskKey: "quality", Status: StageStatusPending},
			{TaskKey: "reflect", Status: StageStatusPending},
		},
	}}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	if err := l.controlSkip("42"); err != nil {
		t.Fatalf("controlSkip: %v", err)
	}

	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	// Order should be removed after cancellation.
	for _, o := range orders.Orders {
		if o.ID == "42" {
			t.Fatal("order 42 should be removed from orders after skip")
		}
	}
}

func TestControlRequeueOrderNotInOrdersFile(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	// Empty orders — order "42" no longer exists.
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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
	err := l.controlRequeue("42")
	if err == nil {
		t.Fatal("expected error for missing order")
	}
	if !strings.Contains(err.Error(), `order "42" not found`) {
		t.Fatalf("error = %q, want order not found", err.Error())
	}
}

func TestControlAdvanceFinalStageActiveOrderFiresDone(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	// Single-stage active order — completing its final stage should mark the
	// tracker issue done.
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{{
		ID: "42", Title: "test", Status: OrderStatusActive,
		Stages: []Stage{{TaskKey: "execute", Status: StageStatusActive}},
	}}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	ar := &fakeTracker{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    ar,
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	trackTestOrder(t, l, "42")

	if err := l.controlAdvance("42"); err != nil {
		t.Fatalf("controlAdvance: %v", err)
	}
	// The final stage of an active order plans the done transition as an
	// effect; completion never calls the tracker itself.
	if got := ar.doneCalls(); len(got) != 0 {
		t.Fatalf("done calls during completion = %#v, want none", got)
	}
	runEffectsUntilIdle(t, l)
	if got := ar.doneCalls(); len(got) != 1 || got[0] != "42" {
		t.Fatalf("done calls = %#v, want [42]", got)
	}
}

func TestControlOrderIDFieldDecodedCorrectly(t *testing.T) {
	// Verify JSON decoding of the renamed field.
	raw := `{"id":"cmd-1","action":"skip","order_id":"42"}`
	var cmd ControlCommand
	if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cmd.OrderID != "42" {
		t.Fatalf("order_id = %q, want 42", cmd.OrderID)
	}
}

// --- Monotonic sequence tests ---

func TestCommandSequenceAssignment(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// Write two control commands.
	controlPath := filepath.Join(runtimeDir, "control.ndjson")
	cmd1, _ := json.Marshal(ControlCommand{ID: "c1", Action: "pause"})
	cmd2, _ := json.Marshal(ControlCommand{ID: "c2", Action: "resume"})
	if err := os.WriteFile(controlPath, append(append(cmd1, '\n'), append(cmd2, '\n')...), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}

	if err := l.processControlCommands(); err != nil {
		t.Fatalf("processControlCommands: %v", err)
	}

	// Both commands should be processed; lastAppliedSeq should be 2.
	if l.cmds.lastAppliedSeq != 2 {
		t.Fatalf("lastAppliedSeq = %d, want 2", l.cmds.lastAppliedSeq)
	}
	if l.cmds.cmdSeqCounter != 2 {
		t.Fatalf("cmdSeqCounter = %d, want 2", l.cmds.cmdSeqCounter)
	}
	if _, ok := l.cmds.processedIDs["c1"]; !ok {
		t.Fatal("c1 should be in processedIDs")
	}
	if _, ok := l.cmds.processedIDs["c2"]; !ok {
		t.Fatal("c2 should be in processedIDs")
	}
}

func TestCommandSequencePersistenceRoundTrip(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// Process a command so lastAppliedSeq is nonzero.
	controlPath := filepath.Join(runtimeDir, "control.ndjson")
	cmd, _ := json.Marshal(ControlCommand{ID: "c1", Action: "pause"})
	if err := os.WriteFile(controlPath, append(cmd, '\n'), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("processControlCommands: %v", err)
	}
	if l.cmds.lastAppliedSeq != 1 {
		t.Fatalf("lastAppliedSeq = %d, want 1", l.cmds.lastAppliedSeq)
	}

	// Persist via writeLastAppliedSeq.
	if err := l.writeLastAppliedSeq(); err != nil {
		t.Fatalf("writeLastAppliedSeq: %v", err)
	}

	// Create a new loop and hydrate — should recover the sequence.
	l2 := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l2.hydrateProcessedCommands(); err != nil {
		t.Fatalf("hydrateProcessedCommands: %v", err)
	}
	if l2.cmds.lastAppliedSeq != 1 {
		t.Fatalf("restored lastAppliedSeq = %d, want 1", l2.cmds.lastAppliedSeq)
	}
	if l2.cmds.cmdSeqCounter != 1 {
		t.Fatalf("restored cmdSeqCounter = %d, want 1", l2.cmds.cmdSeqCounter)
	}
}

func TestCommandSequenceSkipsReplayedCommands(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// Simulate a restored sequence — commands with seq <= 5 were already applied.
	l.cmds.lastAppliedSeq = 5
	l.cmds.cmdSeqCounter = 5

	// Write a command that would get seq=6 (should be applied).
	controlPath := filepath.Join(runtimeDir, "control.ndjson")
	cmd, _ := json.Marshal(ControlCommand{ID: "new-cmd", Action: "pause"})
	if err := os.WriteFile(controlPath, append(cmd, '\n'), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("processControlCommands: %v", err)
	}

	// Should be applied, moving lastAppliedSeq to 6.
	if l.cmds.lastAppliedSeq != 6 {
		t.Fatalf("lastAppliedSeq = %d, want 6", l.cmds.lastAppliedSeq)
	}
	if l.state != StatePaused {
		t.Fatalf("state = %q, want paused", l.state)
	}
}

func TestCommandSequenceIdempotentReplay(t *testing.T) {
	// Simulate crash window: orders.json updated but last-applied-seq not yet written.
	// On restart, the same commands may be re-ingested. The ID-based dedup catches them
	// even if the sequence counter starts from a stale value.
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// First pass: process an enqueue command.
	controlPath := filepath.Join(runtimeDir, "control.ndjson")
	cmd, _ := json.Marshal(ControlCommand{ID: "enq-1", Action: "enqueue", OrderID: "order-1", Prompt: "test"})
	if err := os.WriteFile(controlPath, append(cmd, '\n'), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("first processControlCommands: %v", err)
	}
	orders, _ := l.ordersView()
	if len(orders.Orders) != 1 {
		t.Fatalf("orders after first pass = %d, want 1", len(orders.Orders))
	}

	// Re-inject the same command (simulates incomplete truncate on crash).
	if err := os.WriteFile(controlPath, append(cmd, '\n'), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("second processControlCommands: %v", err)
	}
	orders, _ = l.ordersView()
	if len(orders.Orders) != 1 {
		t.Fatalf("orders after replay = %d, want 1 (idempotent)", len(orders.Orders))
	}
}

func TestProcessControlLineDerivesDeterministicIDWhenMissing(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	now := time.Date(2026, 3, 3, 12, 0, 0, 0, time.UTC)
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        func() time.Time { return now },
		OrdersFile: ordersPath,
	})

	line := `{"action":"pause"}`
	first := l.processControlLine(line)
	second := l.processControlLine(line)

	if first.ID == "" {
		t.Fatal("expected derived command id")
	}
	if first.ID != second.ID {
		t.Fatalf("derived IDs should be deterministic: first=%q second=%q", first.ID, second.ID)
	}
	if !strings.HasPrefix(first.ID, "cmd-auto-") {
		t.Fatalf("derived ID should use cmd-auto prefix: %q", first.ID)
	}
}

func TestProcessControlLineDerivesDistinctIDsForDistinctTimestamps(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	first := l.processControlLine(`{"action":"pause","at":"2026-03-03T12:00:00Z"}`)
	second := l.processControlLine(`{"action":"pause","at":"2026-03-03T12:00:01Z"}`)

	if first.ID == "" || second.ID == "" {
		t.Fatalf("expected derived IDs, got first=%q second=%q", first.ID, second.ID)
	}
	if first.ID == second.ID {
		t.Fatalf("expected distinct IDs for distinct command timestamps: %q", first.ID)
	}
	if l.cmds.lastAppliedSeq != 2 {
		t.Fatalf("lastAppliedSeq = %d, want 2", l.cmds.lastAppliedSeq)
	}
}

func TestFlushStatePersistsLastAppliedSeq(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{}}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	// Process a command.
	controlPath := filepath.Join(runtimeDir, "control.ndjson")
	cmd, _ := json.Marshal(ControlCommand{ID: "c1", Action: "resume"})
	if err := os.WriteFile(controlPath, append(cmd, '\n'), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("processControlCommands: %v", err)
	}

	// Flush state.
	if err := l.flushState(); err != nil {
		t.Fatalf("flushState: %v", err)
	}

	// Verify the file was written.
	data, err := os.ReadFile(filepath.Join(runtimeDir, "last-applied-seq"))
	if err != nil {
		t.Fatalf("read last-applied-seq: %v", err)
	}
	if strings.TrimSpace(string(data)) != "1" {
		t.Fatalf("last-applied-seq file = %q, want '1'", strings.TrimSpace(string(data)))
	}
}

func TestFailedOrderRequiresRequeueBeforeDispatch(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{{
		ID: "42", Title: "test", Status: OrderStatusFailed,
		Stages: []Stage{{TaskKey: "execute", Status: StageStatusFailed}},
	}}}); err != nil {
		t.Fatalf("write orders: %v", err)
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
	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if idx, _ := activeStageForOrder(orders.Orders[0]); orders.Orders[0].Status != OrderStatusFailed || idx != -1 {
		t.Fatalf("before requeue: order status = %q, dispatchable stage = %d, want failed with none", orders.Orders[0].Status, idx)
	}

	if err := l.controlRequeue("42"); err != nil {
		t.Fatalf("controlRequeue: %v", err)
	}
	orders, err = readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders after requeue: %v", err)
	}
	if idx, stage := activeStageForOrder(orders.Orders[0]); orders.Orders[0].Status != OrderStatusActive || idx != 0 || stage.Status != StageStatusPending {
		t.Fatalf("after requeue: order status = %q, dispatchable stage = %d, want active with stage 0 pending", orders.Orders[0].Status, idx)
	}
}
