package loop

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/failure"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func TestCycleClassifiesOrdersNextPromotionFailureAsDegrade(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	ordersNextPath := filepath.Join(runtimeDir, "orders-next.json")
	if err := os.WriteFile(ordersNextPath, []byte("{not-json"), 0o644); err != nil {
		t.Fatalf("write orders-next: %v", err)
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

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	envelope := requireLastLoopFailureEnvelope(t, l)
	if envelope.Path != "build.promote_orders_next" {
		t.Fatalf("path = %q, want %q", envelope.Path, "build.promote_orders_next")
	}
	if envelope.Class != CycleFailureClassDegradeContinue {
		t.Fatalf("class = %q, want %q", envelope.Class, CycleFailureClassDegradeContinue)
	}
	if envelope.Recoverability != failure.FailureRecoverabilityDegrade {
		t.Fatalf("recoverability = %q, want %q", envelope.Recoverability, failure.FailureRecoverabilityDegrade)
	}
	if envelope.AgentMistake == nil {
		t.Fatal("agent mistake should be classified for rejected orders-next")
	}
	if envelope.AgentMistake.Owner != failure.FailureOwnerSchedulerAgent {
		t.Fatalf("owner = %q, want %q", envelope.AgentMistake.Owner, failure.FailureOwnerSchedulerAgent)
	}
	if envelope.AgentMistake.SchedulerReason != SchedulerMistakeReasonOrdersNextRejected {
		t.Fatalf("scheduler reason = %q, want %q", envelope.AgentMistake.SchedulerReason, SchedulerMistakeReasonOrdersNextRejected)
	}
	if envelope.AgentMistake.Scope != failure.FailureScopeSystem {
		t.Fatalf("scope = %q, want %q", envelope.AgentMistake.Scope, failure.FailureScopeSystem)
	}

	events := readNDJSON(t, filepath.Join(runtimeDir, "loop-events.ndjson"))
	promotions := findEvents(events, LoopEventPromotionFailed)
	if len(promotions) == 0 {
		t.Fatal("expected promotion.failed event")
	}
	var payload PromotionFailedPayload
	if err := json.Unmarshal(promotions[len(promotions)-1].Payload, &payload); err != nil {
		t.Fatalf("parse promotion payload: %v", err)
	}
	if payload.AgentMistake == nil {
		t.Fatal("promotion.failed payload missing agent_mistake classification")
	}
	if payload.AgentMistake.Owner != failure.FailureOwnerSchedulerAgent {
		t.Fatalf("payload owner = %q, want %q", payload.AgentMistake.Owner, failure.FailureOwnerSchedulerAgent)
	}
	if payload.AgentMistake.SchedulerReason != SchedulerMistakeReasonOrdersNextRejected {
		t.Fatalf("payload scheduler reason = %q, want %q", payload.AgentMistake.SchedulerReason, SchedulerMistakeReasonOrdersNextRejected)
	}
	if payload.Failure == nil {
		t.Fatal("promotion.failed payload missing failure classification")
	}
	if payload.Failure.Class != failure.FailureClassAgentMistake {
		t.Fatalf("payload failure class = %q, want %q", payload.Failure.Class, failure.FailureClassAgentMistake)
	}
	if payload.Failure.Recoverability != failure.FailureRecoverabilityRecoverable {
		t.Fatalf("payload failure recoverability = %q, want %q", payload.Failure.Recoverability, failure.FailureRecoverabilityRecoverable)
	}
	if payload.Failure.CycleClass != CycleFailureClassDegradeContinue {
		t.Fatalf("payload cycle class = %q, want %q", payload.Failure.CycleClass, CycleFailureClassDegradeContinue)
	}
}

func TestCycleDoesNotClassifyBackendPromotionFailureAsSchedulerMistake(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	ordersNextPath := filepath.Join(runtimeDir, "orders-next.json")
	if err := os.WriteFile(ordersNextPath, []byte(`{"orders":[]}`), 0o644); err != nil {
		t.Fatalf("write orders-next: %v", err)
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

	if err := l.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	if err := os.Remove(ordersPath); err != nil {
		t.Fatalf("remove orders.json: %v", err)
	}
	if err := os.Mkdir(ordersPath, 0o755); err != nil {
		t.Fatalf("replace orders.json with directory: %v", err)
	}

	_, _, err := l.prepareOrdersForCycle(mise.Brief{}, false)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}

	envelope := requireLastLoopFailureEnvelope(t, l)
	if envelope.Path != "build.promote_orders_next" {
		t.Fatalf("path = %q, want %q", envelope.Path, "build.promote_orders_next")
	}
	if envelope.Class != CycleFailureClassDegradeContinue {
		t.Fatalf("class = %q, want %q", envelope.Class, CycleFailureClassDegradeContinue)
	}
	if envelope.AgentMistake != nil {
		t.Fatalf("agent mistake = %#v, want nil for backend promotion failure", envelope.AgentMistake)
	}

	events := readNDJSON(t, filepath.Join(runtimeDir, "loop-events.ndjson"))
	promotions := findEvents(events, LoopEventPromotionFailed)
	if len(promotions) == 0 {
		t.Fatal("expected promotion.failed event")
	}
	var payload PromotionFailedPayload
	if err := json.Unmarshal(promotions[len(promotions)-1].Payload, &payload); err != nil {
		t.Fatalf("parse promotion payload: %v", err)
	}
	if payload.AgentMistake != nil {
		t.Fatalf("payload agent mistake = %#v, want nil for backend promotion failure", payload.AgentMistake)
	}
	if payload.Failure == nil {
		t.Fatal("payload missing failure classification")
	}
	if payload.Failure.Class != failure.FailureClassWarningOnly {
		t.Fatalf("payload failure class = %q, want %q", payload.Failure.Class, failure.FailureClassWarningOnly)
	}
	if payload.Failure.Recoverability != failure.FailureRecoverabilityDegrade {
		t.Fatalf("payload failure recoverability = %q, want %q", payload.Failure.Recoverability, failure.FailureRecoverabilityDegrade)
	}
}

func TestCycleRepairsMissingLifecycleStatusesWithoutCrashing(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	ordersData := []byte(`{
  "orders": [
    {
      "id": "108",
      "title": "statusless order",
      "stages": [
        {
          "task_key": "execute",
          "skill": "execute",
          "provider": "claude",
          "model": "claude-opus-5-5"
        }
      ]
    }
  ]
}`)
	if err := os.WriteFile(ordersPath, ordersData, 0o644); err != nil {
		t.Fatalf("write orders: %v", err)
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

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle should not fail on missing lifecycle statuses: %v", err)
	}

	repaired, err := orderx.ReadOrders(ordersPath)
	if err != nil {
		t.Fatalf("read repaired orders: %v", err)
	}
	if len(repaired.Orders) != 1 {
		t.Fatalf("orders len = %d, want 1", len(repaired.Orders))
	}
	if err := orderx.ValidateOrderStatus(repaired.Orders[0].Status); err != nil {
		t.Fatalf("order status should be valid after repair: %v", err)
	}
	if len(repaired.Orders[0].Stages) != 1 {
		t.Fatalf("stages len = %d, want 1", len(repaired.Orders[0].Stages))
	}
	if err := orderx.ValidateStageStatus(repaired.Orders[0].Stages[0].Status); err != nil {
		t.Fatalf("stage status should be valid after repair: %v", err)
	}
}

func TestRecoverFromOrdersValidationErrorSchedulesRepair(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	ordersData := []byte(`{
  "orders": [
    {
      "id": "108",
      "title": "existing order",
      "status": "active",
      "stages": [
        {
          "task_key": "execute",
          "skill": "execute",
          "provider": "claude",
          "model": "claude-opus-5-5",
          "status": "pending"
        }
      ]
    }
  ]
}`)
	if err := os.WriteFile(ordersPath, ordersData, 0o644); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	archivedPath := filepath.Join(runtimeDir, "orders-next.json.bad")
	if err := os.WriteFile(archivedPath, []byte(`{"orders":[]}`), 0o644); err != nil {
		t.Fatalf("write archived orders-next: %v", err)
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

	err := l.recoverFromOrdersValidationError(ordersValidationError{
		cause:        stderrors.New(`order "108" appears more than once`),
		archivedPath: archivedPath,
	})
	if err != nil {
		t.Fatalf("recoverFromOrdersValidationError: %v", err)
	}
	if _, ok := l.canonical.Orders["108"]; !ok {
		t.Fatalf("canonical orders = %+v, want existing order 108 kept", l.canonical.Orders)
	}
	if _, ok := l.canonical.Orders[scheduleOrderID]; !ok {
		t.Fatalf("canonical orders = %+v, want schedule repair order created", l.canonical.Orders)
	}
	prepared, err := l.ordersView()
	if err != nil {
		t.Fatalf("orders view: %v", err)
	}
	if !hasScheduleOrder(prepared) || len(prepared.Orders) != 2 {
		t.Fatalf("orders = %+v, want existing order plus schedule repair order", prepared.Orders)
	}
	if !strings.Contains(l.lastPromotionError, archivedPath) {
		t.Fatalf("repair message = %q, want archived path %q", l.lastPromotionError, archivedPath)
	}

	envelope := requireLastLoopFailureEnvelope(t, l)
	if envelope.Path != "build.prepare_orders" {
		t.Fatalf("path = %q, want %q", envelope.Path, "build.prepare_orders")
	}
	if envelope.Class != CycleFailureClassDegradeContinue {
		t.Fatalf("class = %q, want %q", envelope.Class, CycleFailureClassDegradeContinue)
	}
	if envelope.AgentMistake == nil {
		t.Fatal("expected scheduler mistake classification for invalid orders state")
	}
	if envelope.AgentMistake.Owner != failure.FailureOwnerSchedulerAgent {
		t.Fatalf("owner = %q, want %q", envelope.AgentMistake.Owner, failure.FailureOwnerSchedulerAgent)
	}
	if envelope.AgentMistake.SchedulerReason != SchedulerMistakeReasonOrdersNextRejected {
		t.Fatalf("scheduler reason = %q, want %q", envelope.AgentMistake.SchedulerReason, SchedulerMistakeReasonOrdersNextRejected)
	}
}

func TestCycleClassifiesDispatchFailureAsOrderHard(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{
		Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")},
	}); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	rt := newMockRuntime()
	rt.dispatchErr = stderrors.New("dispatch failed")

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	envelope := requireLastLoopFailureEnvelope(t, l)
	if envelope.Path != "cycle.dispatch_terminal" {
		t.Fatalf("path = %q, want %q", envelope.Path, "cycle.dispatch_terminal")
	}
	if envelope.Class != CycleFailureClassOrderHard {
		t.Fatalf("class = %q, want %q", envelope.Class, CycleFailureClassOrderHard)
	}
	if envelope.OrderClass != OrderFailureClassStageTerminal {
		t.Fatalf("order class = %q, want %q", envelope.OrderClass, OrderFailureClassStageTerminal)
	}
	if envelope.Recoverability != failure.FailureRecoverabilityRecoverable {
		t.Fatalf("recoverability = %q, want %q", envelope.Recoverability, failure.FailureRecoverabilityRecoverable)
	}
}

func TestCycleClassifiesFlushFailureAsSystemHard(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{
		Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")},
	}); err != nil {
		t.Fatalf("write orders: %v", err)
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

	brokenRuntimePath := filepath.Join(projectDir, "runtime-file")
	if err := os.WriteFile(brokenRuntimePath, []byte("not-a-directory"), 0o644); err != nil {
		t.Fatalf("write broken runtime path: %v", err)
	}

	barrierCalls := 0
	l.TestFlushBarrier = func() {
		barrierCalls++
		if barrierCalls == 1 {
			// The write after the barrier is last-applied-seq, which is
			// skipped until a command has been applied.
			l.runtimeDir = brokenRuntimePath
			l.cmds.lastAppliedSeq = 1
		}
	}

	err := l.Cycle(context.Background())
	if err == nil {
		t.Fatal("cycle should fail when flushState cannot write last-applied-seq")
	}
	if barrierCalls == 0 {
		t.Fatal("flush barrier was not called")
	}

	envelope := requireLoopFailureEnvelope(t, err)
	if envelope.Path != "persist.flush_state" {
		t.Fatalf("path = %q, want %q", envelope.Path, "persist.flush_state")
	}
	if envelope.Class != CycleFailureClassSystemHard {
		t.Fatalf("class = %q, want %q", envelope.Class, CycleFailureClassSystemHard)
	}
	if envelope.Recoverability != failure.FailureRecoverabilityHard {
		t.Fatalf("recoverability = %q, want %q", envelope.Recoverability, failure.FailureRecoverabilityHard)
	}
}

func requireLoopFailureEnvelope(t *testing.T, err error) LoopFailureEnvelope {
	t.Helper()
	var envelope LoopFailureEnvelope
	if !stderrors.As(err, &envelope) {
		t.Fatalf("error = %T (%v), want LoopFailureEnvelope", err, err)
	}
	return envelope
}

func requireLastLoopFailureEnvelope(t *testing.T, l *Loop) LoopFailureEnvelope {
	t.Helper()
	if l.lastLoopFailure == nil {
		t.Fatal("lastLoopFailure should be set")
	}
	return *l.lastLoopFailure
}
