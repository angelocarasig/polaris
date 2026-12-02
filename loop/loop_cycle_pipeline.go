package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/dispatch"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
)

func (l *Loop) buildCycleBrief(ctx context.Context) (mise.Brief, []string, bool, bool, error) {
	l.refreshAdoptedTargets()
	brief, warnings, miseChanged, err := l.deps.Mise.Build(ctx, l.snapshotActiveSummary(), l.snapshotRecentHistory())
	if err != nil {
		return mise.Brief{}, warnings, false, false, err
	}
	l.backlog = brief.Backlog
	if l.state != StateRunning && l.state != StateIdle {
		return brief, warnings, false, miseChanged, nil
	}
	if l.state == StateIdle {
		l.setState(StateRunning)
	}
	return brief, warnings, true, miseChanged, nil
}

// mergeOrdersNext reads and validates orders-next.json and classifies each
// incoming order against canonical state. Does NOT apply anything or handle
// promotion side effects (cooldown, events, failure classification).
func (l *Loop) mergeOrdersNext() (promotion, error) {
	return consumeOrdersNext(l.deps.OrdersNextFile, l.canonical, l.registry, l.config)
}

// handlePromotionResult processes an orders-next promotion: error
// classification, cooldown management, and one order_created or
// order_amended event per incoming order.
func (l *Loop) handlePromotionResult(result promotion, err error) error {
	if err != nil {
		var validationErr ordersValidationError
		if errors.As(err, &validationErr) {
			return l.recoverFromOrdersValidationError(validationErr)
		}
		l.handlePromotionError(err)
		return nil
	}
	if !result.Promoted {
		return nil
	}

	l.logger.Info("orders-next promoted")
	l.schedulePromoted = true
	l.lastPromotionError = ""
	// A proposal replacing a failed order with a PR requeues it on that
	// PR, as GitHub has it: refused when it merged, fresh when it closed.
	prStates := map[string]string{}
	kept := make([]IncomingOrder, 0, len(result.Orders))
	for _, incoming := range result.Orders {
		if incoming.Intent == OrderIntentCreated {
			prState, refusal := l.proposedOrderPRState(incoming.Order.ID)
			if refusal != "" {
				result.Refused = append(result.Refused, refusal)
				continue
			}
			prStates[incoming.Order.ID] = prState
		}
		kept = append(kept, incoming)
	}
	result.Orders = kept
	l.reportDroppedProposals(result.Unresolved, result.Refused)
	if len(result.Orders) == 0 {
		l.scheduleNothingUntil = l.deps.Now().Add(5 * time.Minute)
		l.logger.Info("schedule produced no orders, entering cooldown")
	} else {
		l.scheduleNothingUntil = time.Time{}
	}
	for _, incoming := range result.Orders {
		var err error
		if incoming.Intent == OrderIntentAmended {
			err = l.emitOrderAmended(incoming.Order)
		} else {
			err = l.emitOrderCreatedOnPR(incoming.Order, prStates[incoming.Order.ID])
		}
		if err != nil {
			l.handlePromotionError(err)
			return nil
		}
	}
	if err := l.writeProjectionState(); err != nil {
		l.handlePromotionError(err)
		return nil
	}
	if err := os.Remove(l.deps.OrdersNextFile); err != nil && !os.IsNotExist(err) {
		l.handlePromotionError(fmt.Errorf("remove orders-next.json: %w", err))
		return nil
	}
	if err := l.cancelSupersededActiveCooks(); err != nil {
		l.handlePromotionError(err)
		return nil
	}
	return nil
}

// reportDroppedProposals makes what a promotion left out a loud failure
// rather than a silent one: stages no installed skill runs, and orders
// refused (refusedProposal). Each gets a promotion.failed event and a
// warning in the loop's log naming the order (and the stage and missing
// skill); the next scheduler is told; and the snapshot warns until a
// promotion leaves nothing out.
func (l *Loop) reportDroppedProposals(unresolved []orderx.UnresolvedStage, refused []string) {
	l.unresolvedWarnings = nil
	if len(unresolved) == 0 && len(refused) == 0 {
		return
	}
	var lines []string
	for _, u := range unresolved {
		dropped := "the stage was dropped"
		if u.OrderDropped {
			dropped = "the order was dropped, as none of its stages resolve"
		}
		reason := fmt.Sprintf("order %s stage %d (%s): no skill %q is installed, so %s", u.OrderID, u.Index+1, u.TaskKey, u.MissingSkill(), dropped)
		_ = l.events.Emit(LoopEventPromotionFailed, PromotionFailedPayload{Reason: reason})
		l.logger.Warn("orders-next stage dropped: its skill is not installed", "order", u.OrderID, "stage", u.Index+1, "task_key", u.TaskKey, "skill", u.MissingSkill(), "order_dropped", u.OrderDropped)
		l.unresolvedWarnings = append(l.unresolvedWarnings, reason+"; install the skill (polaris skills install) and schedule it again")
		lines = append(lines, "- "+reason)
	}
	for _, reason := range refused {
		_ = l.events.Emit(LoopEventPromotionFailed, PromotionFailedPayload{Reason: reason})
		l.logger.Warn("orders-next order refused", "reason", reason)
		l.unresolvedWarnings = append(l.unresolvedWarnings, reason)
		lines = append(lines, "- "+reason)
	}
	l.lastPromotionError = "The loop could not schedule some of your last orders:\n" +
		strings.Join(lines, "\n") +
		"\nThose are not scheduled. Schedule only stages whose skills are listed, never an order ID that is already completed, and tell the user what is missing."
}

// cancelSupersededActiveCooks cancels each active cook whose order is gone
// from canonical state or whose stage a promotion replaced.
func (l *Loop) cancelSupersededActiveCooks() error {
	for orderID, cook := range l.cooks.activeCooksByOrder {
		order, ok := legacyOrderView(l.canonical, orderID)
		if !ok {
			if err := l.cancelSupersededCook(orderID, cook); err != nil {
				return err
			}
			continue
		}
		_, currentStage := activeStageForOrder(order)
		if currentStage == nil {
			if err := l.cancelSupersededCook(orderID, cook); err != nil {
				return err
			}
			continue
		}
		if sameStageDefinition(cook.stage, *currentStage) {
			continue
		}
		if err := l.cancelSupersededCook(orderID, cook); err != nil {
			return err
		}
	}
	return nil
}

// cancelSupersededCook kills a superseded cook and forgets it. When a promotion
// replaced the cook's stage, the order_amended event already reset that stage
// to pending, so the order resumes from canonical state without a further
// write.
func (l *Loop) cancelSupersededCook(orderID string, cook *cookHandle) error {
	l.cancelCook(orderID, cook, "order amendment superseded active stage, cancelling cook")
	return nil
}

// stopOrderCook kills the order's live cook, if it has one, and ends its
// driver kept open for review. The order is already terminal, so the cook's
// result is recorded as cancelled and its stage stays as the reducer left
// it.
func (l *Loop) stopOrderCook(orderID, reason string) {
	if cook, ok := l.cooks.activeCooksByOrder[orderID]; ok {
		l.cancelCook(orderID, cook, reason)
	}
	l.endReviewDriver(orderID, reason)
}

// cancelCook force-kills a cook, records it as cancelled, forgets it and
// removes its worktree, keeping the branch.
func (l *Loop) cancelCook(orderID string, cook *cookHandle, reason string) {
	if cook == nil || cook.session == nil {
		delete(l.cooks.activeCooksByOrder, orderID)
		return
	}
	l.logger.Info(reason,
		"order", orderID,
		"session", cook.session.ID(),
		"stage", cook.stage.TaskKey)
	if err := cook.session.ForceKill(); err != nil {
		l.logger.Warn("cancel cook force kill failed",
			"order", orderID,
			"session", cook.session.ID(),
			"error", err)
	}
	l.trackCookCompleted(cook, StageResult{
		SessionID:   cook.session.ID(),
		Status:      StageResultCancelled,
		CompletedAt: l.deps.Now(),
	})
	delete(l.cooks.activeCooksByOrder, orderID)
	l.cleanupCookWorktree(cook)
}

// handlePromotionError classifies and emits events for a failed orders-next
// promotion. Always marks schedulePromoted so the schedule order can complete.
func (l *Loop) handlePromotionError(err error) {
	payload := PromotionFailedPayload{Reason: err.Error()}
	if isOrdersNextRejectedError(err) {
		mistake := newSchedulerMistakeEnvelope(SchedulerMistakeReasonOrdersNextRejected)
		l.classifySchedulerMistake(
			"build.promote_orders_next",
			"orders-next promotion failed",
			err,
			SchedulerMistakeReasonOrdersNextRejected,
		)
		payload.AgentMistake = &mistake
		failureMetadata := eventFailureMetadataForLoop(CycleFailureClassDegradeContinue, "", &mistake)
		payload.Failure = &failureMetadata
	} else {
		l.classifyDegrade(
			"build.promote_orders_next",
			"orders-next promotion failed",
			err,
		)
		failureMetadata := eventFailureMetadataForLoop(CycleFailureClassDegradeContinue, "", nil)
		payload.Failure = &failureMetadata
	}
	l.logger.Warn("orders-next promotion failed", "error", err)
	l.lastPromotionError = err.Error()
	_ = l.events.Emit(LoopEventPromotionFailed, payload)
	// Mark promoted so the schedule order can complete and a new
	// schedule can be spawned. Without this, the schedule order
	// stays active forever and the loop deadlocks.
	l.schedulePromoted = true
}

// ensureScheduleIfNeeded checks whether a schedule order needs to be
// bootstrapped or injected. Handles idle transition, empty-backlog bootstrap,
// and mise-change injection.
func (l *Loop) ensureScheduleIfNeeded(brief mise.Brief, orders *OrdersFile, miseChanged bool) (idle bool, err error) {
	if len(l.cooks.activeCooksByOrder) == 0 && len(l.cooks.adoptedTargets) == 0 && !hasNonScheduleOrders(*orders) {
		idle, err = l.bootstrapScheduleIfEmpty(brief, orders)
		if err != nil || idle {
			return idle, err
		}
	}
	if miseChanged && !l.hasActiveScheduleCook() && !hasScheduleOrder(*orders) {
		refreshed, err := l.createScheduleOrder()
		if err != nil {
			return false, err
		}
		*orders = refreshed
		l.logger.Info("mise changed, injecting schedule order")
	}
	return false, nil
}

// createScheduleOrder emits order_created for a fresh schedule order and
// refreshes orders from the result. It replaces a terminal schedule order
// and is a no-op while one is live.
func (l *Loop) createScheduleOrder() (OrdersFile, error) {
	if err := l.emitOrderCreated(scheduleOrder(l.config, "")); err != nil {
		return OrdersFile{}, err
	}
	if err := l.writeProjectionState(); err != nil {
		return OrdersFile{}, err
	}
	return l.ordersView()
}

// bootstrapScheduleIfEmpty handles the case where no non-schedule orders
// exist and no cooks are active. If no schedule order exists, either
// transitions to idle or bootstraps one.
func (l *Loop) bootstrapScheduleIfEmpty(brief mise.Brief, orders *OrdersFile) (idle bool, err error) {
	if hasScheduleOrder(*orders) {
		return false, nil
	}
	if len(brief.Backlog) == 0 || l.scheduleNothingCooldownActive() {
		l.setState(StateIdle)
		return true, nil
	}
	refreshed, err := l.createScheduleOrder()
	if err != nil {
		return false, err
	}
	*orders = refreshed
	l.logger.Info("orders empty, bootstrapping schedule")
	return false, nil
}

// prepareOrdersForCycle applies any orders-next promotion and schedule
// injection as canonical events, then returns the refreshed orders. Existing
// orders are not re-normalized: incoming orders are normalized once, at
// promotion.
func (l *Loop) prepareOrdersForCycle(brief mise.Brief, miseChanged bool) (OrdersFile, bool, error) {
	if !l.canonicalLoaded {
		if err := l.loadOrBootstrapCanonical(); err != nil {
			return OrdersFile{}, false, err
		}
	}
	result, err := l.mergeOrdersNext()
	if err := l.handlePromotionResult(result, err); err != nil {
		return OrdersFile{}, false, err
	}

	// Reset cooldown when backlog changes (mise content changed).
	if miseChanged {
		l.scheduleNothingUntil = time.Time{}
	}

	orders, err := l.ordersView()
	if err != nil {
		return OrdersFile{}, false, err
	}

	idle, err := l.ensureScheduleIfNeeded(brief, &orders, miseChanged)
	if err != nil {
		return OrdersFile{}, false, err
	}
	if idle {
		return OrdersFile{}, false, nil
	}
	// A live scheduler keeps its schedule order, so the injection above
	// never fires for it: tell it about new backlog items instead.
	l.wakeIdleScheduler()

	return orders, true, nil
}

// recoverFromOrdersValidationError handles scheduler orders that parsed but
// failed validation. It records a repair message for the next schedule
// prompt and creates a schedule order to carry it. Canonical orders are left
// as they are: a create for a live schedule order is a no-op.
func (l *Loop) recoverFromOrdersValidationError(validationErr ordersValidationError) error {
	l.classifySchedulerMistake(
		"build.prepare_orders",
		"orders validation failed, requesting scheduler repair",
		validationErr,
		SchedulerMistakeReasonOrdersNextRejected,
	)

	archivedPath := strings.TrimSpace(validationErr.archivedPath)
	if archivedPath != "" {
		if _, err := os.Stat(archivedPath); err != nil {
			archivedPath = ""
		}
	}
	repairMessage := "The loop rejected scheduler-produced orders during preparation.\n" +
		"Fix this issue in your next orders-next.json output:\n" + validationErr.Error()
	if archivedPath != "" {
		repairMessage += "\nInvalid orders snapshot: " + archivedPath
	}
	l.lastPromotionError = repairMessage
	mistake := newSchedulerMistakeEnvelope(SchedulerMistakeReasonOrdersNextRejected)
	failureMetadata := eventFailureMetadataForLoop(CycleFailureClassDegradeContinue, "", &mistake)
	_ = l.events.Emit(LoopEventPromotionFailed, PromotionFailedPayload{
		Reason:       validationErr.Error(),
		AgentMistake: &mistake,
		Failure:      &failureMetadata,
	})
	l.scheduleNothingUntil = time.Time{}
	// Let a live schedule order complete so the repair schedule can run.
	l.schedulePromoted = true

	if _, err := l.createScheduleOrder(); err != nil {
		return fmt.Errorf("recover invalid orders: %w", err)
	}

	l.logger.Warn("orders validation failed, requested schedule repair",
		"error", validationErr,
		"archived_orders", archivedPath)
	return nil
}

// planCycleSpawns plans this cycle's dispatches from canonical state as it
// stands now, after promotion and any order audit.
func (l *Loop) planCycleSpawns(brief mise.Brief, capacity int) ([]dispatchCandidate, error) {
	if !l.canonicalLoaded {
		if err := l.loadOrBootstrapCanonical(); err != nil {
			return nil, err
		}
	}
	// A stage parked for review is busy in canonical state, so its order
	// waits without an external blocker.
	blockedOrders := make(map[string]string, len(brief.Tickets))
	for targetID := range activeTicketTargetSet(brief) {
		blockedOrders[targetID] = "ticketed"
	}

	// The scheduler's busy stage counts in canonical state like a ticket's,
	// but max_concurrency is tickets only: give its slot back.
	for orderID := range l.canonical.OrderBusyIndex() {
		if isLoopControlOrder(orderID) {
			capacity++
		}
	}
	plan := dispatch.PlanDispatches(l.canonical, capacity, blockedOrders)
	if len(plan.Candidates) == 0 {
		return nil, nil
	}

	candidates := make([]dispatchCandidate, 0, len(plan.Candidates))
	for _, candidate := range plan.Candidates {
		candidates = append(candidates, dispatchCandidate{
			OrderID:    candidate.OrderID,
			StageIndex: candidate.StageIndex,
			Stage:      legacyStageFromNode(candidate.Stage),
		})
	}
	return candidates, nil
}

// spawnPlannedCandidates spawns each planned candidate whose stage is still
// pending in canonical state. Spawning one cook can rebuild the registry and
// audit orders away, so each candidate is checked again just before it
// spawns, and one that is no longer dispatchable is skipped.
func (l *Loop) spawnPlannedCandidates(ctx context.Context, candidates []dispatchCandidate) error {
	for _, cand := range candidates {
		if l.atMaxConcurrency() {
			break
		}
		order, ok := l.dispatchableOrder(cand)
		if !ok {
			l.logger.Info("dispatch candidate no longer pending, skipping",
				"order", cand.OrderID,
				"stage", cand.StageIndex)
			continue
		}
		if err := l.spawnCook(ctx, cand, order, spawnOptions{}); err != nil {
			return err
		}
	}
	return nil
}

// dispatchableOrder returns the candidate's order from canonical state when
// the order can still dispatch and the candidate's stage is still pending.
func (l *Loop) dispatchableOrder(cand dispatchCandidate) (Order, bool) {
	node, ok := l.canonical.Orders[cand.OrderID]
	if !ok {
		return Order{}, false
	}
	switch node.Status {
	case state.OrderPending, state.OrderActive, state.OrderLanding:
	default:
		return Order{}, false
	}
	if cand.StageIndex < 0 || cand.StageIndex >= len(node.Stages) {
		return Order{}, false
	}
	switch node.Stages[cand.StageIndex].Status {
	case "", state.StagePending:
	default:
		return Order{}, false
	}
	return legacyOrderFromNode(node), true
}
