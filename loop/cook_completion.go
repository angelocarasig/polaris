package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
)

func (l *Loop) drainCompletions(ctx context.Context) error {
	if err := l.releaseHeldCompletions(ctx); err != nil {
		return err
	}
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
	if l.holdForOrderBranchWriter(cook, result) {
		return nil
	}
	l.trackCookCompleted(cook, result)
	delete(l.cooks.activeCooksByOrder, cook.orderID)
	if err := l.handleCompletion(ctx, cook, result.Status, string(result.Status)); err != nil {
		return l.failCompletion(ctx, cook, err)
	}
	return nil
}

// holdForOrderBranchWriter holds the result of a stage that finished in the
// order worktree while a writer agent works there: committing now would
// sweep the writer's unfinished files into the stage's commit. The stage
// stays running, its cook active, until the writer ends.
func (l *Loop) holdForOrderBranchWriter(cook *cookHandle, result StageResult) bool {
	if result.Status != StageResultCompleted || isScheduleStage(cook.stage) || cook.worktreeName != orderWorktreeName(cook.orderID) {
		return false
	}
	writer, busy := l.canonical.Orders[cook.orderID].OrderBranchWriter()
	if !busy {
		return false
	}
	if _, held := l.cooks.heldCompletions[cook.orderID]; !held {
		l.logger.Info("stage finished; its completion waits for the writer agent on the order branch",
			"order", cook.orderID, "stage", cook.stageIndex, "agent", writer.ID)
	}
	l.cooks.heldCompletions[cook.orderID] = result
	return true
}

// heldWriterIdleLimit is how long an order-branch writer may go without
// activity while a finished stage is held for it.
const heldWriterIdleLimit = 30 * time.Minute

// failIdleHeldWriters fails the order-branch writer a held stage waits for
// once it has had no activity for heldWriterIdleLimit, so a stuck writer
// cannot hold the stage forever. Its session is stopped as a failed agent's.
// While the loop is paused, draining or stopping it fails none: the pause
// may be why the writer is idle.
func (l *Loop) failIdleHeldWriters(ctx context.Context) error {
	if !l.canStartAgents(ctx) {
		return nil
	}
	for orderID := range l.cooks.heldCompletions {
		writer, busy := l.canonical.Orders[orderID].OrderBranchWriter()
		if !busy {
			continue
		}
		last, err := agentwatch.LastActivity(l.runtimeDir, writer)
		if err != nil {
			l.logger.Warn("read held writer's activity failed", "order", orderID, "agent", writer.ID, "error", err)
			continue
		}
		idle := l.deps.Now().Sub(last)
		if idle <= heldWriterIdleLimit {
			continue
		}
		l.logger.Warn("order-branch writer idle while a finished stage waits; failing it", "order", orderID, "agent", writer.ID, "idle", idle)
		if err := l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
			OrderID: orderID, AgentID: writer.ID,
			Error: fmt.Sprintf("no activity for %s while the order's finished stage waited for it; failed so the stage can complete", idle.Round(time.Minute)),
		}); err != nil {
			return err
		}
	}
	return nil
}

// releaseHeldCompletions applies the held results of orders that no longer
// have a writer on the order branch: it ended, or the order ended and
// stopped it.
func (l *Loop) releaseHeldCompletions(ctx context.Context) error {
	for orderID, result := range l.cooks.heldCompletions {
		if _, busy := l.canonical.Orders[orderID].OrderBranchWriter(); busy {
			continue
		}
		delete(l.cooks.heldCompletions, orderID)
		if err := l.applyStageResult(ctx, result); err != nil {
			return err
		}
	}
	return nil
}

// failCompletion fails a stage whose completion could not be recorded, so one
// bad completion does not stop the loop. A schedule stage's error is returned.
func (l *Loop) failCompletion(ctx context.Context, cook *cookHandle, err error) error {
	if isScheduleStage(cook.stage) {
		return err
	}
	l.logger.Warn("stage completion failed", "order", cook.orderID, "stage", cook.stageIndex, "err", err)
	return l.failStage(ctx, cook, "stage completion failed: "+err.Error())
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
	if l.orderFinishedBeforeSession(cook, status) {
		return nil
	}

	if resultStatus == StageResultCompleted {
		if isScheduleStage(cook.stage) {
			return l.handleScheduleCompletion(cook)
		}
		// The driver's session ending is not the order finishing: only
		// `polaris order ready` says it is.
		if l.isDriveStage(cook.stage) && !l.driverFinished(cook) {
			return l.failStage(ctx, cook, "the driver's session ended without `polaris order ready`; the order is not done")
		}
		blocked, msg := l.processStageMessage(cook)
		if blocked {
			return nil
		}
		pushedBranch, err := l.sessionPushedBranch(cook)
		if err != nil {
			return err
		}
		if pushedBranch {
			return l.failStage(ctx, cook, errSpritesDelivery)
		}
		// An agent session completes however it ends, so a land stage
		// fails by reporting an outcome other than merged.
		if outcome := l.landFailureOutcome(cook); outcome != "" {
			return l.failStage(ctx, cook, "land: "+outcome)
		}
		headSHA, err := l.commitStage(cook)
		if err != nil {
			return l.failStage(ctx, cook, fmt.Sprintf("commit stage: %v", err))
		}
		l.logger.Info("stage committed",
			"order", cook.orderID, "stage", cook.stageIndex, "worktree", cook.worktreeName, "head", headSHA)
		if err := l.emitEventChecked(ingest.EventStageCompleted, stageCompletedPayload(cook, headSHA, l.stageBase(cook))); err != nil {
			return err
		}
		return l.advanceAndPersist(ctx, cook, msg)
	}

	return l.handleStageFailure(ctx, cook, resultStatus, status)
}

// orderFinishedBeforeSession reports whether the cook's order was already
// terminal when its session ended: pr_merged or a close can finish an order
// while a land session still runs. The reducer settled the order and its
// stages when it closed it, and the close's cleanup owns the worktree, so the
// result is dropped without committing, touching the worktree or recording a
// stage or order failure.
func (l *Loop) orderFinishedBeforeSession(cook *cookHandle, status string) bool {
	if isScheduleStage(cook.stage) {
		return false
	}
	order, ok := l.canonical.Orders[cook.orderID]
	if !ok || !order.Status.IsTerminal() {
		return false
	}
	l.logger.Info("session ended after its order finished; result dropped",
		"order", cook.orderID, "stage", cook.stageIndex, "order_status", string(order.Status), "session_status", status)
	return true
}

// landNoOutcome is the failure of a land stage that reported no outcome.
const landNoOutcome = "no outcome reported"

// landFailureOutcome returns why a completed land stage failed: the outcome
// its last stage_message reported, or landNoOutcome when it reported none.
// It returns "" for other stages and for an explicit merged.
func (l *Loop) landFailureOutcome(cook *cookHandle) string {
	_, stage, ok := l.canonical.LookupStage(cook.orderID, cook.stageIndex)
	if !ok || stage.Kind != state.StageKindLand {
		return ""
	}
	var outcome string
	if cook.session != nil {
		if msg := l.readStageMessage(cook.session.ID()); msg != nil {
			outcome = stringx.Normalize(msg.Outcome)
		}
	}
	switch outcome {
	case "merged":
		return ""
	case "":
		return landNoOutcome
	default:
		return outcome
	}
}

// landStageHead returns the order worktree's head for a failed land stage,
// and "" for other stages or when the head can't be read. The order goes
// back to review and its PR is published again, so the land agent's own
// commits (a CI fix) have their attribution removed first.
func (l *Loop) landStageHead(cook *cookHandle) string {
	name := strings.TrimSpace(cook.worktreeName)
	if !l.isLandStage(cook) || name == "" || l.deps.Worktree == nil {
		return ""
	}
	head, err := l.deps.Worktree.Head(name)
	if err != nil {
		l.logger.Warn("read land stage head", "order", cook.orderID, "worktree", name, "err", err)
		return ""
	}
	head = strings.TrimSpace(head)
	sanitized, err := l.sanitizeOrderBranch(cook.orderID, name, head)
	if err != nil {
		l.logger.Warn("sanitize land stage commits", "order", cook.orderID, "worktree", name, "err", err)
		return head
	}
	return sanitized
}

// stageCompletedPayload is the stage_completed payload of a cook whose stage
// left the order branch at headSHA on baseSHA. An empty baseSHA leaves the
// recorded base as it is.
func stageCompletedPayload(cook *cookHandle, headSHA, baseSHA string) map[string]any {
	payload := map[string]any{
		"order_id":      cook.orderID,
		"stage_index":   cook.stageIndex,
		"attempt_id":    dispatchAttemptID(cook.orderID, cook.stageIndex, cook.attempt),
		"session_id":    sessionIDPtr(cook),
		"worktree_name": cook.worktreeName,
		"head_sha":      headSHA,
	}
	if baseSHA != "" {
		payload["base_sha"] = baseSHA
	}
	return payload
}

// commitStage commits the stage's changes to the order branch, removes AI
// attribution from the order's commit messages, and returns the branch
// head, which is unchanged when the stage changed nothing and every message
// was clean. Nothing merges into the integration branch: the order is
// reviewed as one PR. A land stage's branch is not rewritten: it reports
// merged only after GitHub squash-merged it with its own message.
// A stage never gets here while a writer agent works on the order branch:
// holdForOrderBranchWriter holds its completion until the writer ends.
func (l *Loop) commitStage(cook *cookHandle) (string, error) {
	name := strings.TrimSpace(cook.worktreeName)
	if name == "" {
		return "", nil
	}
	head, err := l.deps.Worktree.CommitAll(name, stageCommitMessage(cook.orderID, cook.stage.TaskKey))
	if err != nil || l.isLandStage(cook) {
		return head, err
	}
	return l.sanitizeOrderBranch(cook.orderID, name, head)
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
		_ = l.parkStageForReview(cook, "blocked by stage message: "+stageMsg.Message)
		return true, nil
	}
	l.forwardToScheduler(cook, "stage_message", stageMsg.Message, nil)
	return false, &stageMsg.Message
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
	// land may have rebased and pushed before failing, so the order returns
	// to review at the branch's real head.
	if head := l.landStageHead(cook); head != "" {
		payload["head_sha"] = head
		if base := l.stageBase(cook); base != "" {
			payload["base_sha"] = base
		}
	}
	if err := l.emitEventChecked(ingest.EventStageFailed, payload); err != nil {
		return err
	}
	if err := l.writeProjectionState(); err != nil {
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
			if failErr := l.failCompletion(ctx, cook, err); failErr != nil {
				return failErr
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
