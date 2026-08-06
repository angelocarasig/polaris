package loop

import (
	"encoding/json"
	stderrors "errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
)

// promotionTestRegistry knows every task type the promotion tests schedule.
func promotionTestRegistry() taskreg.Registry {
	names := []string{"schedule", "execute", "quality", "reflect", "adversarial-review"}
	skills := make([]skill.SkillMeta, 0, len(names))
	for _, name := range names {
		skills = append(skills, skill.SkillMeta{
			Name:        name,
			Path:        "/skills/" + name,
			Frontmatter: skill.Frontmatter{Schedule: "test"},
		})
	}
	return taskreg.NewFromSkills(skills)
}

// applyPromotion reduces a promotion into canonical state the same way the
// loop does: one order_created or order_amended event per incoming order.
func applyPromotion(t *testing.T, canonical state.State, result promotion, reg taskreg.Registry) state.State {
	t.Helper()
	for i, incoming := range result.Orders {
		eventType := ingest.EventOrderCreated
		var payload any = orderCreatedPayload(incoming.Order, reg)
		if incoming.Intent == OrderIntentAmended {
			eventType = ingest.EventOrderAmended
			payload = orderAmendedPayload(incoming.Order, reg)
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s payload: %v", eventType, err)
		}
		next, _, err := reducer.Reduce(canonical, ingest.StateEvent{
			ID:        ingest.EventID(i + 1),
			Type:      string(eventType),
			Timestamp: time.Now().UTC(),
			Payload:   raw,
		})
		if err != nil {
			t.Fatalf("reduce %s: %v", eventType, err)
		}
		canonical = next
	}
	return canonical
}

// consumeOrdersNextAndPersist promotes nextPath into the orders at
// ordersPath through canonical events, then writes the legacy projection
// back to ordersPath.
func consumeOrdersNextAndPersist(t *testing.T, nextPath, ordersPath string) promotion {
	t.Helper()

	existing, err := orderx.ReadOrders(ordersPath)
	if err != nil {
		t.Fatalf("read existing orders: %v", err)
	}
	canonical := synthesizeCanonicalState(existing, state.RunModeAuto, time.Now().UTC(), promotionTestRegistry())
	result, err := consumeOrdersNext(nextPath, canonical, promotionTestRegistry(), config.DefaultConfig())
	if err != nil {
		t.Fatalf("consumeOrdersNext: %v", err)
	}
	if result.Promoted {
		canonical = applyPromotion(t, canonical, result, promotionTestRegistry())
		if err := orderx.WriteOrdersAtomic(ordersPath, legacyOrdersView(canonical)); err != nil {
			t.Fatalf("write promoted orders: %v", err)
		}
		if err := os.Remove(nextPath); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove orders-next.json: %v", err)
		}
	}
	return result
}

// newPromotionTestLoop builds a loop over a temp project whose orders.json
// holds existing.
func newPromotionTestLoop(t *testing.T, existing OrdersFile) (*Loop, string) {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	if err := writeOrdersAtomic(filepath.Join(runtimeDir, "orders.json"), existing); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	return newPromotionTestLoopAt(t, projectDir)
}

// newPromotionTestLoopAt builds a loop over an existing project and loads its
// canonical state, from state.snapshot.json when one exists.
func newPromotionTestLoopAt(t *testing.T, projectDir string) (*Loop, string) {
	t.Helper()
	runtimeDir := paths.New(projectDir).State
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: promotionTestRegistry(),
		Now:      time.Now,
	})
	if err := l.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	return l, runtimeDir
}

func orderIDs(orders OrdersFile) []string {
	ids := make([]string, 0, len(orders.Orders))
	for _, order := range orders.Orders {
		ids = append(ids, order.ID)
	}
	return ids
}

func TestConsumeOrdersNextClassifiesIntentAgainstCanonical(t *testing.T) {
	dir := t.TempDir()
	nextPath := filepath.Join(dir, "orders-next.json")
	canonical := state.State{Orders: map[string]state.OrderNode{
		"live":    {OrderID: "live", Status: state.OrderActive},
		"pending": {OrderID: "pending", Status: state.OrderPending},
		"failed":  {OrderID: "failed", Status: state.OrderFailed},
		"done":    {OrderID: "done", Status: state.OrderCompleted},
	}}
	stage := []orderx.CompactStage{{Do: "execute", With: "claude", Model: "claude-opus-5-5"}}
	writeCompactOrders(t, nextPath, orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{
			{ID: "live", Stages: stage},
			{ID: "pending", Stages: stage},
			{ID: "failed", Stages: stage},
			{ID: "done", Stages: stage},
			{ID: "new", Stages: stage},
		},
	})

	result, err := consumeOrdersNext(nextPath, canonical, promotionTestRegistry(), config.DefaultConfig())
	if err != nil {
		t.Fatalf("consumeOrdersNext: %v", err)
	}
	want := map[string]OrderIntent{
		"live":    OrderIntentAmended,
		"pending": OrderIntentAmended,
		"failed":  OrderIntentCreated,
		"done":    OrderIntentCreated,
		"new":     OrderIntentCreated,
	}
	if len(result.Orders) != len(want) {
		t.Fatalf("incoming orders = %d, want %d", len(result.Orders), len(want))
	}
	for _, incoming := range result.Orders {
		if incoming.Intent != want[incoming.Order.ID] {
			t.Errorf("order %q intent = %q, want %q", incoming.Order.ID, incoming.Intent, want[incoming.Order.ID])
		}
	}
	if _, err := os.Stat(nextPath); err != nil {
		t.Fatalf("consumeOrdersNext must leave orders-next.json for the caller: %v", err)
	}
}

func TestConsumeOrdersNextNormalizesIncomingOrders(t *testing.T) {
	dir := t.TempDir()
	nextPath := filepath.Join(dir, "orders-next.json")
	writeCompactOrders(t, nextPath, orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{
			{ID: "known", Stages: []orderx.CompactStage{{Do: "execute"}}},
			{ID: "unknown", Stages: []orderx.CompactStage{{Do: "deploy", With: "claude", Model: "claude-opus-5-5"}}},
		},
	})
	cfg := config.DefaultConfig()
	cfg.Routing.Defaults.Provider = "codex"
	cfg.Routing.Defaults.Model = "gpt-5.4"

	result, err := consumeOrdersNext(nextPath, state.State{}, promotionTestRegistry(), cfg)
	if err != nil {
		t.Fatalf("consumeOrdersNext: %v", err)
	}
	if len(result.Orders) != 1 || result.Orders[0].Order.ID != "known" {
		t.Fatalf("incoming orders = %+v, want only the known order", result.Orders)
	}
	stage := result.Orders[0].Order.Stages[0]
	if stage.Provider != "codex" || stage.Model != "gpt-5.4" {
		t.Fatalf("stage routing = %s/%s, want routing defaults codex/gpt-5.4", stage.Provider, stage.Model)
	}
	if result.EmptyPromotion {
		t.Fatal("a non-empty proposal must not count as an empty promotion")
	}
}

func TestPromotionCopiesStageKindFromRegistry(t *testing.T) {
	dir := t.TempDir()
	nextPath := filepath.Join(dir, "orders-next.json")
	writeCompactOrders(t, nextPath, orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{{ID: "deliver", Stages: []orderx.CompactStage{
			{Do: "execute", With: "claude", Model: "claude-opus-5-5"},
			{Do: "verify", With: "claude", Model: "claude-opus-5-5"},
			{Do: "land", With: "claude", Model: "claude-opus-5-5"},
		}}},
	})
	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "test"}},
		{Name: "verify", Path: "/skills/verify", Frontmatter: skill.Frontmatter{Schedule: "test", StageKind: "proof"}},
		{Name: "land", Path: "/skills/land", Frontmatter: skill.Frontmatter{StageKind: "land"}},
	})

	result, err := consumeOrdersNext(nextPath, state.State{}, reg, config.DefaultConfig())
	if err != nil {
		t.Fatalf("consumeOrdersNext: %v", err)
	}
	canonical := applyPromotion(t, state.State{}, result, reg)

	order, ok := canonical.Orders["deliver"]
	if !ok {
		t.Fatal("deliver order missing from canonical state")
	}
	want := []state.StageKind{"", state.StageKindProof, state.StageKindLand}
	if len(order.Stages) != len(want) {
		t.Fatalf("stages = %+v, want %d stages (the unschedulable land stage must survive validation)", order.Stages, len(want))
	}
	for i, kind := range want {
		if order.Stages[i].Kind != kind {
			t.Errorf("stage %d (%s) kind = %q, want %q", i, order.Stages[i].TaskKey, order.Stages[i].Kind, kind)
		}
	}
}

// stageKindTestRegistry has a schedulable execute skill and a land skill
// registered only through stage_kind.
func stageKindTestRegistry() taskreg.Registry {
	return taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "schedule", Path: "/skills/schedule", Frontmatter: skill.Frontmatter{Schedule: "test"}},
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "test"}},
		{Name: "land", Path: "/skills/land", Frontmatter: skill.Frontmatter{StageKind: "land"}},
	})
}

func assertStageKinds(t *testing.T, label string, stages []state.StageNode, want []state.StageKind) {
	t.Helper()
	if len(stages) != len(want) {
		t.Fatalf("%s: stages = %+v, want %d stages", label, stages, len(want))
	}
	for i, kind := range want {
		if stages[i].Kind != kind {
			t.Errorf("%s: stage %d (%s) kind = %q, want %q", label, i, stages[i].TaskKey, stages[i].Kind, kind)
		}
	}
}

// Stage kind and delivery live only in canonical state: legacy orders carry
// neither. Nothing reads orders.json back into canonical state, so both
// survive stage events, projection writes and a restart from the snapshot.
func TestStageKindAndDeliverySurviveEventsAndRestart(t *testing.T) {
	l, runtimeDir := newPromotionTestLoop(t, OrdersFile{})
	l.registry = stageKindTestRegistry()
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{{ID: "deliver", Stages: []orderx.CompactStage{
			{Do: "execute", With: "claude", Model: "claude-opus-5-5"},
			{Do: "land", With: "claude", Model: "claude-opus-5-5"},
		}}},
	})
	if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	want := []state.StageKind{"", state.StageKindLand}
	assertStageKinds(t, "after promotion", l.canonical.Orders["deliver"].Stages, want)

	deliver := l.canonical.Orders["deliver"]
	deliver.Delivery = &state.OrderDeliveryNode{Branch: "polaris/deliver", BaseSHA: "abc123"}
	l.canonical.Orders["deliver"] = deliver
	attempt := map[string]any{"order_id": "deliver", "stage_index": 0, "attempt_id": "deliver-0-attempt-0", "session_id": "s-deliver"}
	if err := l.emitOrderEvent(ingest.EventDispatchCompleted, attempt); err != nil {
		t.Fatalf("emit dispatch_completed: %v", err)
	}
	if err := l.emitOrderEvent(ingest.EventStageCompleted, map[string]any{
		"order_id":    "deliver",
		"stage_index": 0,
		"attempt_id":  "deliver-0-attempt-0",
		"mergeable":   false,
	}); err != nil {
		t.Fatalf("emit stage_completed: %v", err)
	}
	if err := l.writeProjectionState(); err != nil {
		t.Fatalf("writeProjectionState: %v", err)
	}
	if err := l.persistCanonicalCheckpoint(); err != nil {
		t.Fatalf("persistCanonicalCheckpoint: %v", err)
	}
	assertStageKinds(t, "after stage_completed", l.canonical.Orders["deliver"].Stages, want)

	restarted, _ := newPromotionTestLoopAt(t, l.projectDir)
	restarted.registry = stageKindTestRegistry()
	got := restarted.canonical.Orders["deliver"]
	if got.Stages[0].Status != state.StageCompleted {
		t.Fatalf("stage 0 status after restart = %q, want completed", got.Stages[0].Status)
	}
	assertStageKinds(t, "after restart", got.Stages, want)
	if got.Delivery == nil || got.Delivery.Branch != "polaris/deliver" || got.Delivery.BaseSHA != "abc123" {
		t.Fatalf("delivery after restart = %+v, want branch and base sha kept", got.Delivery)
	}
}

func TestSynthesizeCanonicalStateSetsStageKind(t *testing.T) {
	legacy := OrdersFile{Orders: []Order{{ID: "deliver", Status: OrderStatusActive, Stages: []Stage{
		{TaskKey: "execute", Status: StageStatusCompleted},
		{TaskKey: "land", Status: StageStatusPending},
	}}}}
	canonical := synthesizeCanonicalState(legacy, state.RunModeAuto, time.Now().UTC(), stageKindTestRegistry())
	assertStageKinds(t, "synthesized", canonical.Orders["deliver"].Stages, []state.StageKind{"", state.StageKindLand})
}

func TestConsumeOrdersNextRejectsDuplicateIncomingIDs(t *testing.T) {
	dir := t.TempDir()
	nextPath := filepath.Join(dir, "orders-next.json")
	stage := []orderx.CompactStage{{Do: "execute", With: "claude", Model: "claude-opus-5-5"}}
	writeCompactOrders(t, nextPath, orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{{ID: "dup", Stages: stage}, {ID: "dup", Stages: stage}},
	})

	_, err := consumeOrdersNext(nextPath, state.State{}, promotionTestRegistry(), config.DefaultConfig())
	var validationErr ordersValidationError
	if !stderrors.As(err, &validationErr) {
		t.Fatalf("err = %v, want ordersValidationError", err)
	}
	if validationErr.archivedPath != nextPath+".bad" {
		t.Fatalf("archived path = %q, want %q", validationErr.archivedPath, nextPath+".bad")
	}
	if _, err := os.Stat(nextPath + ".bad"); err != nil {
		t.Fatalf("invalid orders-next.json should be archived: %v", err)
	}
}

func TestPrepareOrdersPromotesThroughCanonicalEvents(t *testing.T) {
	l, runtimeDir := newPromotionTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "failed", Title: "old", Status: OrderStatusFailed, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusFailed},
		}},
		{ID: "live", Title: "live", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Skill: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusCompleted},
			{TaskKey: "quality", Skill: "quality", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
		}},
	}})
	nextPath := filepath.Join(runtimeDir, "orders-next.json")
	writeCompactOrders(t, nextPath, orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{
			{ID: "failed", Title: "restarted", Stages: []orderx.CompactStage{{Do: "execute", With: "claude", Model: "claude-opus-5-5"}}},
			{ID: "live", Title: "live", Stages: []orderx.CompactStage{
				{Do: "execute", With: "claude", Model: "claude-opus-5-5"},
				{Do: "reflect", With: "claude", Model: "claude-opus-5-5"},
			}},
			{ID: "new", Title: "new", Stages: []orderx.CompactStage{{Do: "execute", With: "claude", Model: "claude-opus-5-5"}}},
		},
	})

	orders, shouldContinue, err := l.prepareOrdersForCycle(mise.Brief{}, false)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if !shouldContinue {
		t.Fatal("expected cycle to continue")
	}

	restarted := l.canonical.Orders["failed"]
	if restarted.Status != state.OrderPending || restarted.Title != "restarted" {
		t.Fatalf("failed order = %+v, want replaced by a pending order", restarted)
	}
	live := l.canonical.Orders["live"]
	if len(live.Stages) != 2 || live.Stages[0].Status != state.StageCompleted || live.Stages[1].TaskKey != "reflect" {
		t.Fatalf("live order stages = %+v, want completed execute then pending reflect", live.Stages)
	}
	if _, ok := l.canonical.Orders["new"]; !ok {
		t.Fatal("new order missing from canonical state")
	}
	if got, want := orderIDs(orders), []string{"failed", "live", "new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prepared order ids = %v, want %v", got, want)
	}

	// The prepared orders and orders.json both match canonical state.
	wantOrders := legacyOrdersView(l.canonical).Orders
	if !reflect.DeepEqual(orders.Orders, wantOrders) {
		t.Fatalf("prepared orders diverged from canonical\nprepared: %+v\ncanonical: %+v", orders.Orders, wantOrders)
	}
	onDisk, err := orderx.ReadOrders(filepath.Join(runtimeDir, "orders.json"))
	if err != nil {
		t.Fatalf("read orders.json: %v", err)
	}
	if !reflect.DeepEqual(onDisk.Orders, wantOrders) {
		t.Fatalf("orders.json diverged from canonical\nfile: %+v\ncanonical: %+v", onDisk.Orders, wantOrders)
	}
	if _, err := os.Stat(nextPath); !os.IsNotExist(err) {
		t.Fatalf("orders-next.json should be removed after promotion, stat err = %v", err)
	}
	if !l.schedulePromoted {
		t.Fatal("promotion should mark the schedule as promoted")
	}
}

func TestEnsureScheduleRecreatesTerminalScheduleOrder(t *testing.T) {
	l, _ := newPromotionTestLoop(t, OrdersFile{Orders: []Order{
		scheduleOrder(config.DefaultConfig(), ""),
		{ID: "work", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
		}},
	}})
	schedule := l.canonical.Orders[scheduleOrderID]
	schedule.Status = state.OrderCompleted
	schedule.Stages[0].Status = state.StageCompleted
	l.canonical.Orders[scheduleOrderID] = schedule

	brief := mise.Brief{}
	orders, _, err := l.prepareOrdersForCycle(brief, true)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}

	recreated := l.canonical.Orders[scheduleOrderID]
	if recreated.Status != state.OrderPending || recreated.Stages[0].Status != state.StagePending {
		t.Fatalf("schedule order = %+v, want a fresh pending schedule order", recreated)
	}
	if !hasScheduleOrder(orders) {
		t.Fatalf("prepared orders = %v, want the schedule order", orderIDs(orders))
	}
	if _, ok := l.canonical.Orders["work"]; !ok {
		t.Fatal("schedule injection must not touch other orders")
	}
}

func TestPrepareOrdersValidationErrorKeepsCanonicalOrders(t *testing.T) {
	l, runtimeDir := newPromotionTestLoop(t, OrdersFile{Orders: []Order{
		{ID: "work", Status: OrderStatusActive, Stages: []Stage{
			{TaskKey: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
		}},
	}})
	stage := []orderx.CompactStage{{Do: "execute", With: "claude", Model: "claude-opus-5-5"}}
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{{ID: "dup", Stages: stage}, {ID: "dup", Stages: stage}},
	})

	orders, _, err := l.prepareOrdersForCycle(mise.Brief{}, false)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if _, ok := l.canonical.Orders["work"]; !ok {
		t.Fatalf("canonical orders = %v, want existing order kept", orderIDs(orders))
	}
	if _, ok := l.canonical.Orders["dup"]; ok {
		t.Fatal("rejected orders must not be created")
	}
	if !hasScheduleOrder(orders) {
		t.Fatalf("prepared orders = %v, want a schedule repair order", orderIDs(orders))
	}
	if l.lastPromotionError == "" {
		t.Fatal("expected a repair message for the next schedule prompt")
	}

	events := findEvents(readNDJSON(t, filepath.Join(runtimeDir, "loop-events.ndjson")), LoopEventPromotionFailed)
	if len(events) != 1 {
		t.Fatalf("promotion.failed events = %d, want 1", len(events))
	}
	var payload PromotionFailedPayload
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatalf("parse promotion.failed payload: %v", err)
	}
	if payload.AgentMistake == nil || payload.Failure == nil {
		t.Fatalf("payload = %+v, want agent mistake and failure metadata", payload)
	}
}
