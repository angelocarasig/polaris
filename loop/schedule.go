package loop

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/schemadoc"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

const scheduleOrderID = "schedule"
const scheduleBootstrapOrderID = "oops-bootstrap-schedule"
const scheduleSkillExamplePath = "https://github.com/angelocarasig/polaris/tree/main/library/skills/schedule/"
const scheduleSkillExampleHint = "github.com/angelocarasig/polaris/library/skills/schedule/"

func isScheduleStage(stage Stage) bool {
	return strings.EqualFold(strings.TrimSpace(stage.TaskKey), scheduleOrderID)
}

func isScheduleOrder(order Order) bool {
	return strings.EqualFold(strings.TrimSpace(order.ID), scheduleOrderID)
}

// isLoopControlOrder reports whether orderID names an order the loop injects
// to restore its own scheduling: the schedule order and the schedule
// bootstrap order. They run in the main checkout and are never delivered.
func isLoopControlOrder(orderID string) bool {
	id := strings.TrimSpace(orderID)
	return strings.EqualFold(id, scheduleOrderID) || strings.EqualFold(id, scheduleBootstrapOrderID)
}

func isScheduleBootstrapOrder(order Order) bool {
	return strings.EqualFold(strings.TrimSpace(order.ID), scheduleBootstrapOrderID)
}

// hasNonScheduleOrders reports whether any order other than the schedule
// order holds work. An in_review order waits on an external decision, so it
// neither blocks scheduling nor keeps the loop out of idle; a landing order
// still counts because its land stage is live work.
func hasNonScheduleOrders(orders OrdersFile) bool {
	for _, order := range orders.Orders {
		if order.Status == orderx.OrderStatusInReview {
			continue
		}
		if !isScheduleOrder(order) {
			return true
		}
	}
	return false
}

func hasScheduleOrder(orders OrdersFile) bool {
	for _, order := range orders.Orders {
		if isScheduleOrder(order) {
			return true
		}
	}
	return false
}

func hasScheduleBootstrapOrder(orders OrdersFile) bool {
	for _, order := range orders.Orders {
		if isScheduleBootstrapOrder(order) {
			return true
		}
	}
	return false
}

func (l *Loop) hasTaskType(taskKey string) bool {
	_, ok := l.registry.ByKey(strings.TrimSpace(taskKey))
	return ok
}

func (l *Loop) hasActiveScheduleCook() bool {
	for _, cook := range l.cooks.activeCooksByOrder {
		if isScheduleStage(cook.stage) {
			return true
		}
	}
	return false
}

func bootstrapScheduleOrder(cfg config.Config) OrdersFile {
	return OrdersFile{
		Orders: []Order{
			scheduleOrder(cfg, ""),
		},
	}
}

func scheduleOrder(cfg config.Config, prompt string) Order {
	order := Order{
		ID:     scheduleOrderID,
		Title:  "scheduling tasks based on your backlog",
		Status: OrderStatusActive,
		Stages: []Stage{
			{
				TaskKey:  scheduleOrderID,
				Skill:    "schedule",
				Provider: strings.TrimSpace(cfg.Routing.Defaults.Provider),
				Model:    strings.TrimSpace(cfg.Routing.Defaults.Model),
				Status:   StageStatusPending,
			},
		},
	}
	prompt = strings.TrimSpace(prompt)
	if prompt != "" {
		order.Rationale = "Chef steer: " + prompt
	}
	return order
}

func scheduleBootstrapOopsOrder(cfg config.Config) Order {
	return Order{
		ID:        scheduleBootstrapOrderID,
		Title:     "bootstrapping missing schedule skill",
		Rationale: "Schedule task type is unavailable; bootstrap scheduler skill first.",
		Status:    OrderStatusActive,
		Stages: []Stage{
			{
				TaskKey:  "oops",
				Skill:    "oops",
				Provider: strings.TrimSpace(cfg.Routing.Defaults.Provider),
				Model:    strings.TrimSpace(cfg.Routing.Defaults.Model),
				Status:   StageStatusPending,
				Prompt: strings.Join([]string{
					"Schedule skill is missing. Bootstrap it now so Polaris can recover scheduler dispatch.",
					"Create `.polaris/skills/schedule/SKILL.md` with proper frontmatter including `schedule:`.",
					"Use `" + scheduleSkillExamplePath + "` as the primary example (also referenced as `" + scheduleSkillExampleHint + "`).",
					"Adapt the scheduling rules to this project's backlog and workflow.",
					"You are in the project's main checkout, so the loop picks the skill up as soon as you write it.",
				}, "\n"),
			},
		},
	}
}

func (l *Loop) spawnSchedule(ctx context.Context, order Order, attempt int, resumePrompt string) error {
	l.schedulePromoted = false // reset: new schedule dispatch invalidates prior promotion
	name := scheduleOrderID
	stageIndex, stagePtr := activeStageForOrder(order)
	if stageIndex < 0 || stagePtr == nil {
		return fmt.Errorf("schedule order has no active or pending stage")
	}
	stage := *stagePtr

	skillName := nonEmpty(stage.Skill, "schedule")
	if _, ok := l.registry.ByKey(skillName); !ok && l.bootstrapInFlight != nil {
		// Bootstrap session is already running; avoid belt-and-suspenders
		// registry rebuild churn on every cycle while it creates the skill.
		return nil
	}
	// Belt-and-suspenders: ensure the schedule skill is fresh before dispatch.
	if !l.ensureSkillFresh(skillName) {
		return l.spawnBootstrapIfNeeded(ctx, order)
	}

	taskTypesPrompt := buildOrderTaskTypesPrompt(l.registry.Schedulable())
	promotionError := l.lastPromotionError
	l.lastPromotionError = ""
	failures := l.reconciledFailures
	req := loopruntime.DispatchRequest{
		Name:                 name,
		Prompt:               buildSchedulePrompt(skillName, taskTypesPrompt, order, resumePrompt, l.runtimeDir, promotionError, failures, l.lastMiseWarnings),
		Provider:             nonEmpty(stage.Provider, l.config.Routing.Defaults.Provider),
		Model:                nonEmpty(stage.Model, l.config.Routing.Defaults.Model),
		Skill:                skillName,
		WorktreePath:         l.projectDir,
		AllowPrimaryCheckout: true,
		Title:                order.Title,
		RetryCount:           attempt,
	}
	attemptID := dispatchAttemptID(order.ID, stageIndex, attempt)
	l.emitEvent(ingest.EventDispatchRequested, map[string]any{
		"order_id":    order.ID,
		"stage_index": stageIndex,
		"attempt_id":  attemptID,
	})
	session, _, err := l.dispatchSession(ctx, req)
	if err != nil {
		return l.handleCookDispatchFailure(dispatchCandidate{
			OrderID:    order.ID,
			StageIndex: stageIndex,
			Stage:      stage,
		}, stage, "", false, attemptID, err)
	}
	if err := l.writeProjectionState(); err != nil {
		l.logger.Warn("write projection after schedule dispatch failed",
			"order", order.ID,
			"stage", stageIndex,
			"error", err)
	}
	l.reconciledFailures = nil // clear only after successful dispatch
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    order.ID,
			stageIndex: stageIndex,
			stage:      stage,
			plan:       order.Plan,
		},
		orderStatus:  order.Status,
		session:      session,
		worktreeName: "",
		worktreePath: l.projectDir,
		attempt:      attempt,
		generation:   l.nextDispatchGeneration(),
	}
	l.trackCookStarted(cook)
	l.cooks.activeCooksByOrder[order.ID] = cook
	l.baselineSchedulerWake(session.ID())
	l.startSessionWatcher(ctx, cook, false)

	// Emit V2 canonical state events for schedule dispatch.
	l.emitEvent(ingest.EventDispatchCompleted, map[string]any{
		"order_id":    order.ID,
		"stage_index": stageIndex,
		"attempt_id":  attemptID,
		"session_id":  session.ID(),
	})

	l.logger.Info("schedule dispatched", "session", session.ID(), "attempt", attempt)
	return nil
}

// spawnBootstrapIfNeeded dispatches a bootstrap agent to create the
// schedule skill. Returns nil in all cases — the loop continues
// regardless of bootstrap status.
func (l *Loop) spawnBootstrapIfNeeded(ctx context.Context, order Order) error {
	if l.bootstrapExhausted {
		failureMetadata := eventFailureMetadataForLoop(CycleFailureClassDegradeContinue, "", nil)
		l.logger.Warn("bootstrap exhausted — create .polaris/skills/schedule/SKILL.md manually or check bootstrap skill output for errors",
			"attempts", l.bootstrapAttempts)
		_ = l.events.Emit(LoopEventBootstrapExhausted, BootstrapExhaustedPayload{
			Reason:  fmt.Sprintf("bootstrap exhausted after %d attempts — create .polaris/skills/schedule/SKILL.md manually or check bootstrap skill output for errors", l.bootstrapAttempts),
			Failure: &failureMetadata,
		})
		return nil
	}
	if l.bootstrapInFlight != nil {
		return nil
	}

	stage := order.Stages[0]
	provider := nonEmpty(stage.Provider, l.config.Routing.Defaults.Provider)
	model := nonEmpty(stage.Model, l.config.Routing.Defaults.Model)

	prompt := buildBootstrapPrompt(provider)

	name := bootstrapSessionPrefix + scheduleOrderID
	req := loopruntime.DispatchRequest{
		Name:                 name,
		Prompt:               "Create a schedule skill for this project. Follow the system prompt instructions exactly.",
		Provider:             provider,
		Model:                model,
		SystemPrompt:         prompt,
		WorktreePath:         l.projectDir,
		AllowPrimaryCheckout: true,
		Title:                "bootstrapping schedule skill",
	}
	session, _, err := l.dispatchSession(ctx, req)
	if err != nil {
		l.logger.Warn("bootstrap dispatch failed", "error", err, "attempt", l.bootstrapAttempts+1)
		l.bootstrapAttempts++
		if l.bootstrapAttempts >= 3 {
			l.bootstrapExhausted = true
		}
		return nil
	}
	l.bootstrapInFlight = &cookHandle{
		cookIdentity: cookIdentity{
			orderID: order.ID,
			stage: Stage{
				TaskKey:  scheduleOrderID,
				Skill:    "bootstrap",
				Provider: provider,
				Model:    model,
				Runtime:  "process",
			},
		},
		session:      session,
		worktreeName: name,
		worktreePath: l.projectDir,
		generation:   l.nextDispatchGeneration(),
	}
	l.trackCookStarted(l.bootstrapInFlight)
	l.startSessionWatcher(ctx, l.bootstrapInFlight, true)
	return nil
}

func buildSchedulePrompt(skillName, taskTypesPrompt string, order Order, resumePrompt string, runtimeDir string, lastPromotionError string, failures []reconciledFailure, miseWarnings []string) string {
	miseFile := filepath.Join(runtimeDir, "mise.json")
	ordersNextFile := filepath.Join(runtimeDir, "orders-next.json")
	parts := []string{
		"Use Skill(" + skillName + ") to refresh the schedule from " + miseFile + ".",
		"Write to `" + ordersNextFile + "` (not orders.json). The loop promotes it atomically.",
		"Do not modify " + miseFile + ".",
		"Operate fully autonomously. Only ask the user a question when backlog is empty and no actionable work exists; ask whether to add items to .polaris/todos.md or configure [tracker.linear].",
		"You may synthesize orders for task types that don't require backlog items, based on workflow rules in the skill and the task types list below.",
		"Each order is a pipeline of stages. Group related stages into one order.",
		"Failed orders are archived on startup and their details are included below (if any). Use control commands (advance, add-stage, park-review) to manage recovery.",
		ordersSchemaPrompt(),
		taskTypesPrompt,
	}
	if errMsg := strings.TrimSpace(lastPromotionError); errMsg != "" {
		parts = append(parts, "PREVIOUS ORDERS ISSUE: The loop rejected or repaired your recent schedule output. Fix the following issue in your next orders-next.json output:\n"+errMsg)
	}
	if rationale := strings.TrimSpace(order.Rationale); rationale != "" {
		parts = append(parts, "Chef guidance: "+rationale)
	}
	if len(failures) > 0 {
		var fb strings.Builder
		fb.WriteString("Orders failed in a previous session and were archived on startup. Decide whether to re-queue from backlog:")
		for _, f := range failures {
			fb.WriteString("\n- order " + fmt.Sprintf("%q", f.OrderID))
			if f.Title != "" {
				fb.WriteString(" (" + f.Title + ")")
			}
			if f.TaskKey != "" {
				fb.WriteString(": stage " + f.TaskKey + " failed")
			}
			if f.Reason != "" {
				fb.WriteString(" — " + fmt.Sprintf("%q", f.Reason))
			}
		}
		parts = append(parts, fb.String())
	}
	if len(miseWarnings) > 0 {
		var wb strings.Builder
		wb.WriteString("MISE WARNINGS: Building the mise produced warnings:")
		limit := 20
		if len(miseWarnings) < limit {
			limit = len(miseWarnings)
		}
		for _, w := range miseWarnings[:limit] {
			wb.WriteString("\n- " + fmt.Sprintf("%q", w))
		}
		if len(miseWarnings) > 20 {
			wb.WriteString(fmt.Sprintf("\n... and %d more warnings", len(miseWarnings)-20))
		}
		parts = append(parts, wb.String())
	}
	if resume := strings.TrimSpace(resumePrompt); resume != "" {
		parts = append(parts, resume)
	}
	return strings.Join(parts, "\n\n")
}

func buildOrderTaskTypesPrompt(taskTypes []TaskType) string {
	var b strings.Builder
	b.WriteString("Task types you may schedule:")
	if len(taskTypes) == 0 {
		b.WriteString("\n- (none configured)")
		return b.String()
	}
	for _, taskType := range taskTypes {
		key := strings.TrimSpace(taskType.Key)
		if key == "" {
			continue
		}
		schedule := strings.TrimSpace(taskType.Schedule)
		if schedule == "" {
			schedule = key
		}
		b.WriteString("\n- " + key + ": " + schedule)
	}
	return b.String()
}

// rescheduleForChefPrompt replaces the orders nothing is lost with by a
// fresh schedule order that carries the chef's prompt: the schedule order
// itself, and orders that never started and have no branch or PR. Every
// other order (in review, landing, delivered or started) is kept as it is,
// as the registry audit keeps them. It changes nothing when the schedule
// order is already that one, unstarted, and nothing else is replaceable.
func (l *Loop) rescheduleForChefPrompt(prompt string) error {
	next := scheduleOrder(l.config, prompt)
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	var ids []string
	for id, order := range l.canonical.Orders {
		if id == scheduleOrderID || replaceableForChefPrompt(order) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	if len(ids) == 1 && ids[0] == scheduleOrderID && !orderStarted(l.canonical.Orders[scheduleOrderID]) {
		if current, ok := legacyOrderView(l.canonical, scheduleOrderID); ok &&
			reflect.DeepEqual(orderCreatedPayload(current, l.registry), orderCreatedPayload(next, l.registry)) {
			return nil
		}
	}
	if kept := len(l.canonical.Orders) - len(ids); kept > 0 {
		l.logger.Info("chef prompt reschedules; started and delivered orders kept", "replaced", ids, "kept", kept)
	}

	for _, id := range ids {
		if err := l.emitOrderEvent(ingest.EventOrderRemoved, reducer.OrderRemovedPayload{
			OrderID: id,
			Reason:  "rescheduled for chef prompt",
		}); err != nil {
			return err
		}
	}
	if err := l.emitOrderCreated(next); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// replaceableForChefPrompt reports an order a chef prompt may replace:
// one that never started and has no branch or PR, so nothing is lost
// with it. In-review and landing orders never are.
func replaceableForChefPrompt(order state.OrderNode) bool {
	if order.Status == state.OrderInReview || order.Status == state.OrderLanding {
		return false
	}
	return !orderStarted(order) && !order.HasDeliveryWork()
}

func ordersSchemaPrompt() string {
	prompt, err := schemadoc.RenderPromptJSON("orders")
	if err != nil {
		return "orders.json schema (JSON):\n{}\n\nSchema generation error: " + err.Error()
	}
	return prompt
}
