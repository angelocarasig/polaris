package loop

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
)

// controlEventsTestLoop builds a loop with canonical state loaded from
// existing and known routing defaults.
func controlEventsTestLoop(t *testing.T, existing OrdersFile) (*Loop, string) {
	t.Helper()
	l, runtimeDir := newPromotionTestLoop(t, existing)
	l.config.Routing.Defaults.Provider = "claude"
	l.config.Routing.Defaults.Model = "claude-opus-5-5"
	return l, runtimeDir
}

func pendingStage(taskKey string) Stage {
	return Stage{TaskKey: taskKey, Skill: taskKey, Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending}
}

// assertMirrorMatchesCanonical checks the legacy mirror and orders.json both
// equal the projection of canonical state.
func assertMirrorMatchesCanonical(t *testing.T, l *Loop, runtimeDir string) {
	t.Helper()
	want := projection.LegacyOrdersFile(l.canonical).Orders
	mirror, err := l.currentOrders()
	if err != nil {
		t.Fatalf("current orders: %v", err)
	}
	if !reflect.DeepEqual(mirror.Orders, want) {
		t.Fatalf("legacy mirror diverged from canonical\nmirror: %+v\nwant: %+v", mirror.Orders, want)
	}
	onDisk, err := orderx.ReadOrders(filepath.Join(runtimeDir, "orders.json"))
	if err != nil {
		t.Fatalf("read orders.json: %v", err)
	}
	if !reflect.DeepEqual(onDisk.Orders, want) {
		t.Fatalf("orders.json diverged from canonical\nfile: %+v\nwant: %+v", onDisk.Orders, want)
	}
}

func TestControlEnqueueAppliesRoutingDefaults(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{})

	if err := l.controlEnqueue(ControlCommand{OrderID: "task-1", Prompt: "Fix the login bug"}); err != nil {
		t.Fatalf("controlEnqueue: %v", err)
	}
	order, ok := l.canonical.Orders["task-1"]
	if !ok {
		t.Fatal("enqueued order missing from canonical state")
	}
	if order.Status != state.OrderPending || len(order.Stages) != 1 {
		t.Fatalf("order = %+v, want one pending stage", order)
	}
	stage := order.Stages[0]
	if stage.TaskKey != "execute" || stage.Provider != "claude" || stage.Model != "claude-opus-5-5" || stage.Runtime != "process" {
		t.Fatalf("stage = %+v, want execute with routing defaults", stage)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)
}

func TestControlEnqueueRejectsLiveDuplicateAndUnknownTaskType(t *testing.T) {
	l, _ := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "live", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
	}})
	before := l.canonical.LastEventID

	err := l.controlEnqueue(ControlCommand{OrderID: "live", Prompt: "again"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate enqueue err = %v, want already exists", err)
	}
	err = l.controlEnqueue(ControlCommand{OrderID: "odd", TaskKey: "no-such-task", Prompt: "x"})
	if err == nil {
		t.Fatal("expected an error for an unknown task type")
	}
	if l.canonical.LastEventID != before {
		t.Fatal("rejected enqueues must not change canonical state")
	}
}

func TestControlEditItemRefusesRunningStage(t *testing.T) {
	l, _ := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "42", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusActive},
		}},
	}})
	err := l.controlEditItem(ControlCommand{OrderID: "42", Prompt: "new"})
	if err == nil || !strings.Contains(err.Error(), "no editable stage") {
		t.Fatalf("err = %v, want no editable stage", err)
	}
}

func TestControlSkipCancelsCanonicalOrder(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "42", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusCompleted},
			pendingStage("quality"),
		}},
	}})

	if err := l.controlSkip("42"); err != nil {
		t.Fatalf("controlSkip: %v", err)
	}
	order := l.canonical.Orders["42"]
	if order.Status != state.OrderCancelled {
		t.Fatalf("status = %q, want cancelled", order.Status)
	}
	if order.Stages[0].Status != state.StageCompleted || order.Stages[1].Status != state.StageCancelled {
		t.Fatalf("stages = %+v, want completed then cancelled", order.Stages)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)

	if err := l.controlSkip("missing"); err == nil {
		t.Fatal("expected an error for a missing order")
	}
}

func TestControlRequeueTwiceFailsWithoutChange(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "42", Status: OrderStatusFailed, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusFailed},
		}},
	}})

	if err := l.controlRequeue("42"); err != nil {
		t.Fatalf("controlRequeue: %v", err)
	}
	order := l.canonical.Orders["42"]
	if order.Status != state.OrderPending || order.Stages[0].Status != state.StagePending {
		t.Fatalf("order = %+v, want pending", order)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)

	before := l.canonical.Clone()
	err := l.controlRequeue("42")
	if err == nil || !strings.Contains(err.Error(), "not in failed state") {
		t.Fatalf("second requeue err = %v, want not in failed state", err)
	}
	if !reflect.DeepEqual(l.canonical, before) {
		t.Fatal("second requeue changed canonical state")
	}
}

func TestControlReorderSetsSequence(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "a", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
		{ID: "b", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
		{ID: "c", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
	}})

	if err := l.controlReorder(ControlCommand{OrderID: "a", Value: "9"}); err != nil {
		t.Fatalf("controlReorder: %v", err)
	}
	orders, err := l.currentOrders()
	if err != nil {
		t.Fatalf("current orders: %v", err)
	}
	if got, want := orderIDs(orders), []string{"b", "c", "a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order after reorder = %v, want %v", got, want)
	}
	if got := l.canonical.Orders["a"].Sequence; got != 2 {
		t.Fatalf("sequence of a = %d, want 2", got)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)
}

func TestControlAddStageReopensFailedOrder(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "42", Status: OrderStatusFailed, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusFailed},
			pendingStage("reflect"),
		}},
	}})

	if err := l.controlAddStage(ControlCommand{OrderID: "42", TaskKey: "quality", Prompt: "check it"}); err != nil {
		t.Fatalf("controlAddStage: %v", err)
	}
	order := l.canonical.Orders["42"]
	if order.Status != state.OrderPending {
		t.Fatalf("status = %q, want pending", order.Status)
	}
	if len(order.Stages) != 3 {
		t.Fatalf("stages = %+v, want 3", order.Stages)
	}
	added := order.Stages[1]
	if added.TaskKey != "quality" || added.Prompt != "check it" || added.Status != state.StagePending || added.Provider != "claude" {
		t.Fatalf("added stage = %+v", added)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)
}

func TestRemoveOrderMissingIsNoop(t *testing.T) {
	l, _ := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "a", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
	}})
	before := l.canonical.Clone()
	if err := l.removeOrder("missing", "test"); err != nil {
		t.Fatalf("removeOrder: %v", err)
	}
	if !reflect.DeepEqual(l.canonical, before) {
		t.Fatal("removing a missing order changed canonical state")
	}
}

func TestReconcilePendingReviewDropsOrphanThroughReducer(t *testing.T) {
	l, _ := controlEventsTestLoop(t, OrdersFile{})
	l.canonical.PendingReviews = map[string]state.PendingReviewNode{
		"gone": {OrderID: "gone", StageIndex: 0},
	}
	if err := l.loadPendingReview(); err != nil {
		t.Fatalf("load pending review: %v", err)
	}

	if err := l.reconcilePendingReview(); err != nil {
		t.Fatalf("reconcilePendingReview: %v", err)
	}
	if _, ok := l.canonical.PendingReviews["gone"]; ok {
		t.Fatal("orphaned canonical review should be dropped")
	}
	if _, ok := l.cooks.pendingReview["gone"]; ok {
		t.Fatal("orphaned in-memory review should be dropped")
	}
}

func TestRescheduleForChefPromptReplacesOrdersOnce(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "a", Status: OrderStatusActive, Stages: []Stage{pendingStage("execute")}},
		{ID: "b", Status: OrderStatusFailed, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusFailed},
		}},
	}})

	if err := l.rescheduleForChefPrompt("focus on auth"); err != nil {
		t.Fatalf("rescheduleForChefPrompt: %v", err)
	}
	if len(l.canonical.Orders) != 1 {
		t.Fatalf("canonical orders = %v, want only the schedule order", l.canonical.Orders)
	}
	schedule, ok := l.canonical.Orders[scheduleOrderID]
	if !ok || schedule.Rationale != "Chef steer: focus on auth" || schedule.Status != state.OrderPending {
		t.Fatalf("schedule order = %+v", schedule)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)

	before := l.canonical.Clone()
	if err := l.rescheduleForChefPrompt("focus on auth"); err != nil {
		t.Fatalf("second rescheduleForChefPrompt: %v", err)
	}
	if !reflect.DeepEqual(l.canonical, before) {
		t.Fatal("repeating the same chef prompt changed canonical state")
	}
}

func TestPromotionSupersedingActiveCookResumesFromCanonical(t *testing.T) {
	l, runtimeDir := controlEventsTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "97", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Skill: "execute", Prompt: "old prompt", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusActive},
		}},
	}})
	orders, err := l.currentOrders()
	if err != nil {
		t.Fatalf("current orders: %v", err)
	}
	session := &mockSession{id: "sess-97", status: "running", done: make(chan struct{})}
	l.cooks.activeCooksByOrder["97"] = &cookHandle{
		cookIdentity: cookIdentity{orderID: "97", stageIndex: 0, stage: orders.Orders[0].Stages[0]},
		session:      session,
		worktreeName: "97-0-execute",
	}
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{{ID: "97", Stages: []orderx.CompactStage{
			{Do: "execute", With: "claude", Model: "claude-opus-5-5", Prompt: "new prompt"},
		}}},
	})

	if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, nil, false); err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if _, ok := l.cooks.activeCooksByOrder["97"]; ok {
		t.Fatal("superseded cook should be cancelled")
	}
	stage := l.canonical.Orders["97"].Stages[0]
	if stage.Status != state.StagePending || stage.Prompt != "new prompt" {
		t.Fatalf("stage = %+v, want the amended stage pending", stage)
	}
	assertMirrorMatchesCanonical(t, l, runtimeDir)
}
