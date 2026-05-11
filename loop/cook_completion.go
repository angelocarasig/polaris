package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/tracker"
)

func (l *Loop) drainCompletions(ctx context.Context) error {
	drainedAny := false
	for {
		select {
		case result := <-l.completionBuf.completions:
			drainedAny = true
			if err := l.applyStageResult(ctx, result); err != nil {
				return err
			}
		default:
			goto drainedChannel
		}
	}

drainedChannel:
	if !drainedAny && l.watcherCount.Load() > 0 {
		waitCtx := ctx
		if waitCtx == nil {
			waitCtx = context.Background()
		}
		select {
		case result := <-l.completionBuf.completions:
			if err := l.applyStageResult(waitCtx, result); err != nil {
				return err
			}
			for {
				select {
				case late := <-l.completionBuf.completions:
					if err := l.applyStageResult(waitCtx, late); err != nil {
						return err
					}
				default:
					goto lateDrainDone
				}
			}
		case <-time.After(2 * time.Millisecond):
		case <-waitCtx.Done():
		}
	}

lateDrainDone:
	overflow := l.takeCompletionOverflow()
	for _, result := range overflow {
		if err := l.applyStageResult(ctx, result); err != nil {
			return err
		}
	}
	return l.collectAdoptedCompletions(ctx)
}

func (l *Loop) applyStageResult(ctx context.Context, result StageResult) error {
	if result.IsBootstrap {
		l.handleBootstrapResult(result)
		return nil
	}
	cook, exists := l.cooks.activeCooksByOrder[result.OrderID]
	if !exists {
		return nil
	}
	if cook.generation != result.Generation {
		return nil
	}
	l.trackCookCompleted(cook, result)
	delete(l.cooks.activeCooksByOrder, cook.orderID)
	if err := l.handleCompletion(ctx, cook, result.Status, string(result.Status)); err != nil {
		if conflictErr := l.handleMergeConflict(cook, err); conflictErr != nil {
			return conflictErr
		}
	}
	return nil
}

func (l *Loop) handleBootstrapResult(result StageResult) {
	if l.bootstrapInFlight == nil {
		return
	}
	if l.bootstrapInFlight.generation != result.Generation {
		return
	}
	cook := l.bootstrapInFlight
	l.trackCookCompleted(cook, result)
	l.bootstrapInFlight = nil

	if result.Status == StageResultCompleted {
		l.rebuildRegistry()
		_ = l.events.Emit(LoopEventBootstrapCompleted, nil)
		l.logger.Info("bootstrap completed")
		return
	}

	l.bootstrapAttempts++
	if l.bootstrapAttempts >= 3 {
		l.bootstrapExhausted = true
	}
	l.logger.Warn("bootstrap failed", "attempt", l.bootstrapAttempts, "status", string(result.Status))
}

func (l *Loop) handleCompletion(ctx context.Context, cook *cookHandle, resultStatus StageResultStatus, rawStatus string) error {
	status := stringx.Normalize(rawStatus)
	if status == "" {
		status = stringx.Normalize(cook.session.Outcome().Status.String())
	}

	if resultStatus == StageResultCompleted {
		if isScheduleStage(cook.stage) {
			return l.handleScheduleCompletion(cook)
		}
		blocked, msg := l.processStageMessage(cook)
		if blocked {
			return nil
		}
		headSHA, err := l.commitStage(cook)
		if err != nil {
			return l.failStage(ctx, cook, fmt.Sprintf("commit stage: %v", err))
		}
		l.logger.Info("stage committed",
			"order", cook.orderID, "stage", cook.stageIndex, "worktree", cook.worktreeName, "head", headSHA)
		payload := l.mergeLifecyclePayload(cook, false)
		payload["head_sha"] = headSHA
		if err := l.emitEventChecked(ingest.EventStageCompleted, payload); err != nil {
			return err
		}
		return l.completeWithoutMerge(ctx, cook, msg)
	}

	return l.handleStageFailure(ctx, cook, resultStatus, status)
}

// commitStage commits the stage's changes to the order branch and returns the
// branch head, which is unchanged when the stage changed nothing. Nothing
// merges into the integration branch: the order is reviewed as one PR.
func (l *Loop) commitStage(cook *cookHandle) (string, error) {
	name := strings.TrimSpace(cook.worktreeName)
	if name == "" {
		return "", nil
	}
	message := fmt.Sprintf("polaris(%s): %s", cook.orderID, cook.stage.TaskKey)
	return l.deps.Worktree.CommitAll(name, message)
}

// handleScheduleCompletion handles a successful schedule stage completion.
func (l *Loop) handleScheduleCompletion(cook *cookHandle) error {
	l.logger.Info("schedule completed", "session", cook.session.ID())
	_ = l.events.Emit(LoopEventScheduleCompleted, ScheduleCompletedPayload{
		SessionID: cook.session.ID(),
	})
	return l.removeOrder(cook.orderID, "schedule completed")
}

// processStageMessage reads stage_message events from the session and handles
// blocking messages. Returns (blocked, message) where blocked is true if the
// stage message prevents advancement, and message is the non-blocking message
// pointer (nil if no message).
func (l *Loop) processStageMessage(cook *cookHandle) (bool, *string) {
	stageMsg := l.readStageMessage(cook.session.ID())
	if stageMsg == nil {
		return false, nil
	}
	if stageMsg.IsBlocking() {
		l.logger.Info("stage message blocks advance",
			"order", cook.orderID, "session", cook.session.ID())
		l.forwardToScheduler(cook, "stage_message_blocked", stageMsg.Message, nil)
		_ = l.parkPendingReview(cook, "blocked by stage message: "+stageMsg.Message)
		return true, nil
	}
	l.forwardToScheduler(cook, "stage_message", stageMsg.Message, nil)
	return false, &stageMsg.Message
}

// completeWithMerge handles a successful mergeable stage by persisting merge
// metadata and either directly merging or enqueueing to the merge queue.
func (l *Loop) completeWithMerge(ctx context.Context, cook *cookHandle, msg *string) error {
	l.logger.Info("cook completing",
		"order", cook.orderID, "session", cook.session.ID())
	if l.mergeQueue != nil {
		l.mergeQueue.Enqueue(MergeRequest{Cook: cook})
		l.logger.Info("cook queued for merge",
			"order", cook.orderID,
			"session", cook.session.ID(),
			"stage", cook.stageIndex)
		return nil
	}
	if err := l.mergeCookWorktree(ctx, cook); err != nil {
		return err
	}
	if err := l.emitEventChecked(ingest.EventMergeCompleted, map[string]any{
		"order_id":    cook.orderID,
		"stage_index": cook.stageIndex,
	}); err != nil {
		return err
	}
	return l.advanceAndPersist(ctx, cook, msg)
}

// completeWithoutMerge handles a successful non-mergeable stage (e.g. review)
// by advancing directly without merge.
func (l *Loop) completeWithoutMerge(ctx context.Context, cook *cookHandle, msg *string) error {
	return l.advanceAndPersist(ctx, cook, msg)
}

// handleStageFailure handles a cook that exited with a non-success status.
func (l *Loop) handleStageFailure(ctx context.Context, cook *cookHandle, resultStatus StageResultStatus, status string) error {
	// Schedule cooks may write orders-next.json before exiting non-cleanly.
	if isScheduleStage(cook.stage) {
		if _, statErr := os.Stat(l.deps.OrdersNextFile); statErr == nil {
			l.logger.Info("schedule wrote orders-next before failing, treating as complete",
				"session", cook.session.ID())
			return l.removeOrder(cook.orderID, "schedule wrote orders-next before failing")
		}
		if l.schedulePromoted {
			l.logger.Info("schedule already promoted, removing schedule order",
				"session", cook.session.ID())
			return l.removeOrder(cook.orderID, "schedule already promoted")
		}
	}

	// Check for stage_yield — agent declared its deliverable complete before exit.
	if yield := l.readStageYield(cook.session.ID()); yield != nil {
		l.logger.Info("stage_yield overrides non-clean exit",
			"order", cook.orderID, "session", cook.session.ID(), "exit_status", status)
		l.forwardToScheduler(cook, "stage_yield", yield.Message, nil)
		return l.handleCompletion(ctx, cook, StageResultCompleted, "completed")
	}

	reason := "cook exited with status " + status
	if resultStatus == StageResultCancelled {
		reason = "cook cancelled with status " + status
	}
	return l.failStage(nil, cook, reason)
}

func (l *Loop) failStage(_ context.Context, cook *cookHandle, reason string) error {
	if err := l.requireCanonicalOrder(cook.orderID); err != nil {
		return err
	}
	payload := map[string]any{
		"order_id":    cook.orderID,
		"stage_index": cook.stageIndex,
		"error":       reason,
		"attempt_id":  dispatchAttemptID(cook.orderID, cook.stageIndex, cook.attempt),
		"session_id":  sessionIDPtr(cook),
	}
	// A land stage reports why it failed as its last stage message's outcome.
	if cook.session != nil {
		if msg := l.readStageMessage(cook.session.ID()); msg != nil && msg.Outcome != "" {
			payload["land_outcome"] = msg.Outcome
		}
	}
	if err := l.emitEventChecked(ingest.EventStageFailed, payload); err != nil {
		return err
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	if err := l.syncPendingReviewProjection(); err != nil {
		return err
	}
	// A failed land stage sends the order back to review or to a resolve
	// stage, so the order has not failed and still needs its worktree.
	if order, ok := l.canonical.Orders[cook.orderID]; ok && !order.Status.IsTerminal() {
		l.logger.Info("stage failed; order continues",
			"order", cook.orderID, "stage", cook.stageIndex, "status", string(order.Status), "reason", reason)
		l.forwardToScheduler(cook, "stage_failed", reason, nil)
		return nil
	}
	l.recordStageFailure(cook, reason, OrderFailureClassStageTerminal, nil)
	l.classifyOrderHard(
		"cycle.stage_terminal",
		OrderFailureClassStageTerminal,
		cook.orderID,
		cook.stageIndex,
		reason,
		nil,
	)

	l.forwardToScheduler(cook, "stage_failed", reason, nil)
	l.cleanupCookWorktree(cook)
	return nil
}

// advanceAndPersist advances the order stage and persists the result.
// The optional message is included in the stage.completed event payload.
func (l *Loop) advanceAndPersist(ctx context.Context, cook *cookHandle, message ...*string) error {
	if err := l.requireCanonicalOrder(cook.orderID); err != nil {
		return err
	}
	orderStatus := state.OrderLifecycleStatus("")
	if order, ok := l.canonical.Orders[cook.orderID]; ok {
		orderStatus = order.Status
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	if err := l.syncPendingReviewProjection(); err != nil {
		return err
	}
	var msg *string
	if len(message) > 0 {
		msg = message[0]
	}
	_ = l.events.Emit(LoopEventStageCompleted, StageCompletedPayload{
		OrderID:    cook.orderID,
		StageIndex: cook.stageIndex,
		TaskKey:    cook.stage.TaskKey,
		SessionID:  sessionIDPtr(cook),
		Message:    msg,
	})

	if orderStatus == state.OrderCompleted {
		_ = l.events.Emit(LoopEventOrderCompleted, OrderCompletedPayload{
			OrderID: cook.orderID,
		})
		l.removeUnchangedOrderWorktree(cook)
		if strings.EqualFold(strings.TrimSpace(cook.orderID), scheduleBootstrapOrderID) {
			if l.ensureSkillFresh(scheduleOrderID) {
				orders, err := l.ordersView()
				if err != nil {
					return err
				}
				if !hasScheduleOrder(orders) && !hasScheduleBootstrapOrder(orders) {
					if _, err := l.createScheduleOrder(); err != nil {
						return err
					}
				}
				l.scheduleNothingUntil = time.Time{}
				l.logger.Info("schedule bootstrap completed, injected schedule order")
			} else {
				l.logger.Warn("schedule bootstrap completed but schedule skill is still missing")
			}
		}
		// Final stage of a non-failing order: mark its tracker issue done.
		// Orders with no tracker issue (schedule, infrastructure) are not
		// found and need nothing. Phase 31 moves this into an effect.
		ref := tracker.Ref{ID: cook.orderID, Key: cook.orderID}
		if err := l.deps.Tracker.Transition(ctx, ref, tracker.IssueDone); err != nil && !errors.Is(err, tracker.ErrNotFound) {
			return fmt.Errorf("mark tracker issue %s done: %w", cook.orderID, err)
		}
	}
	return nil
}

// forwardToScheduler sends a message to the scheduler session about an event.
// Best-effort — if the scheduler is not alive, the message is dropped and the
// order stays in the orders file for later recovery.
func (l *Loop) forwardToScheduler(cook *cookHandle, eventType string, details string, mistake *AgentMistakeEnvelope) {
	var schedulerCook *cookHandle
	for _, c := range l.cooks.activeCooksByOrder {
		if isScheduleStage(c.stage) {
			schedulerCook = c
			break
		}
	}
	if schedulerCook == nil {
		l.logger.Info("scheduler not active, event stays in orders for later recovery",
			"order", cook.orderID, "event", eventType)
		return
	}
	controller := schedulerCook.session.Controller()
	if !controller.Steerable() {
		l.logger.Info("scheduler not steerable, event stays in orders for later recovery",
			"order", cook.orderID, "event", eventType)
		return
	}
	classification := ""
	if mistake != nil {
		classification = fmt.Sprintf(" owner=%s scope=%s", mistake.Owner, mistake.Scope)
		if reason := agentMistakeReason(mistake); reason != "" {
			classification += " reason=" + reason
		}
	}
	msg := fmt.Sprintf("[%s]%s order=%s stage=%d task=%s: %s",
		eventType, classification, cook.orderID, cook.stageIndex, cook.stage.TaskKey, details)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := controller.SendMessage(ctx, msg); err != nil {
			l.logger.Warn("failed to forward to scheduler", "order", cook.orderID, "err", err)
		}
	}()
}

func (l *Loop) collectAdoptedCompletions(ctx context.Context) error {
	for targetID, sessionID := range l.cooks.adoptedTargets {
		status, ok, err := l.readSessionStatus(sessionID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		switch status {
		case "running", "stuck", "spawning":
			continue
		}
		cook, processable, err := l.buildAdoptedCook(targetID, sessionID, status)
		if err != nil {
			return err
		}
		if !processable {
			l.logger.Info("adopted session dropped", "order", targetID, "session", sessionID)
			l.dropAdoptedTarget(targetID, sessionID)
			continue
		}
		l.logger.Info("adopted session completed", "order", targetID, "session", sessionID, "status", status)
		resultStatus, _ := stageResultFromSessionMetaStatus(status)
		if err := l.handleCompletion(ctx, cook, resultStatus, status); err != nil {
			if conflictErr := l.handleMergeConflict(cook, err); conflictErr != nil {
				return conflictErr
			}
		}
		l.dropAdoptedTarget(targetID, sessionID)
	}
	return nil
}

// readStageMessage reads the most recent stage_message event from a session's
// event log. Returns nil if no stage_message was emitted.
func (l *Loop) readStageMessage(sessionID string) *event.StageMessagePayload {
	reader := event.NewEventReader(l.runtimeDir)
	events, err := reader.ReadSession(sessionID, event.EventFilter{
		Types: map[event.EventType]struct{}{event.EventStageMessage: {}},
	})
	if err != nil || len(events) == 0 {
		return nil
	}
	last := events[len(events)-1]
	var payload event.StageMessagePayload
	if err := json.Unmarshal(last.Payload, &payload); err != nil {
		return nil
	}
	return &payload
}

// readStageYield reads the most recent stage_yield event from a session's
// event log. Returns nil if no stage_yield was emitted.
func (l *Loop) readStageYield(sessionID string) *event.StageYieldPayload {
	reader := event.NewEventReader(l.runtimeDir)
	events, err := reader.ReadSession(sessionID, event.EventFilter{
		Types: map[event.EventType]struct{}{event.EventStageYield: {}},
	})
	if err != nil || len(events) == 0 {
		return nil
	}
	last := events[len(events)-1]
	var payload event.StageYieldPayload
	if err := json.Unmarshal(last.Payload, &payload); err != nil {
		return nil
	}
	return &payload
}

// removeOrder deletes an order from canonical state with an order_removed
// event and rewrites the projections.
func (l *Loop) removeOrder(id string, reason string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("remove order ID missing")
	}
	removed, err := l.emitOrderEventApplied(ingest.EventOrderRemoved, reducer.OrderRemovedPayload{
		OrderID: id,
		Reason:  reason,
	})
	if err != nil {
		return err
	}
	if !removed {
		return nil
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	l.logger.Info("order removed", "order", id, "reason", reason)
	return nil
}
