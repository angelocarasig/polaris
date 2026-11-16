package loop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// A driver that ran `polaris order ready` finishes its drive stage when its
// turn ends, but its session is kept open, idle, while the order is in
// review: the review driver. A steer reaches it with its whole
// conversation and sends the order back to work in a new review round; the
// order's next drive stage (a steer's, a rework's or a re-prove's) runs in
// it rather than in a new session. It ends once the order is done.

// reviewDriverStopGrace is how long an ended review driver has to stop
// after being asked before it is killed.
const reviewDriverStopGrace = 10 * time.Second

// sessionEnded reports whether session has ended.
func sessionEnded(session loopruntime.SessionHandle) bool {
	select {
	case <-session.Done():
		return true
	default:
		return false
	}
}

// isSteerableDriver reports whether cook runs the driver in a session that
// takes messages, whose turns end without its session ending.
func (l *Loop) isSteerableDriver(cook *cookHandle) bool {
	return cook != nil && cook.session != nil && l.isDriveStage(cook.stage) && cook.session.Controller().Steerable()
}

// driverReady reports whether cook's session is its order's driver and ran
// `polaris order ready`.
func (l *Loop) driverReady(cook *cookHandle) bool {
	driver := l.canonical.Orders[cook.orderID].Driver
	return driver != nil && driver.Status == state.AgentDone && driver.SessionID == cook.session.ID()
}

// keepOrEndDriver settles the session of a finished drive stage that is
// still running: kept open for review when it is the order's ready driver
// and its stage completed with the order still open, and killed otherwise.
func (l *Loop) keepOrEndDriver(cook *cookHandle) {
	if !l.isDriveStage(cook.stage) || cook.session == nil || sessionEnded(cook.session) {
		return
	}
	order, ok := l.canonical.Orders[cook.orderID]
	_, stage, staged := l.canonical.LookupStage(cook.orderID, cook.stageIndex)
	if ok && staged && l.isSteerableDriver(cook) && l.driverReady(cook) &&
		!order.Status.IsTerminal() && stage.Status == state.StageCompleted {
		l.parkReviewDriver(cook)
		return
	}
	_ = cook.session.ForceKill()
}

// parkReviewDriver keeps cook's session open as its order's review driver.
func (l *Loop) parkReviewDriver(cook *cookHandle) {
	if l.cooks.reviewDrivers == nil {
		l.cooks.reviewDrivers = map[string]*cookHandle{}
	}
	if cook.released != nil {
		close(cook.released)
		cook.released = nil
	}
	l.cooks.reviewDrivers[cook.orderID] = cook
	l.emitEvent(ingest.EventDriverParked, reducer.DriverSessionPayload{OrderID: cook.orderID, SessionID: cook.session.ID()})
	l.logger.Info("driver session kept open for review", "order", cook.orderID, "session", cook.session.ID())
}

// endReviewDriver ends the order's review driver, if it has one: asked to
// stop, then killed if it has not within reviewDriverStopGrace. A steer
// waiting for it is dropped.
func (l *Loop) endReviewDriver(orderID, reason string) {
	delete(l.cooks.driverSteers, orderID)
	parked, ok := l.cooks.reviewDrivers[orderID]
	if !ok {
		return
	}
	delete(l.cooks.reviewDrivers, orderID)
	session := parked.session
	l.logger.Info(reason+"; ending the driver session kept open for review", "order", orderID, "session", session.ID())
	if !sessionEnded(session) {
		if err := session.Terminate(); err != nil {
			l.logger.Warn("stop review driver failed; killing it", "order", orderID, "session", session.ID(), "error", err)
			_ = session.ForceKill()
		} else {
			go func() {
				select {
				case <-session.Done():
				case <-time.After(reviewDriverStopGrace):
					_ = session.ForceKill()
				}
			}()
		}
	}
	l.emitEvent(ingest.EventDriverEnded, reducer.DriverSessionPayload{OrderID: orderID, SessionID: session.ID()})
}

// endFinishedReviewDrivers ends the review drivers of orders that are done
// (completed, cancelled or failed) or gone, forgets those whose session
// ended on its own, and drops steers waiting for an order that finished.
func (l *Loop) endFinishedReviewDrivers() {
	for orderID, parked := range l.cooks.reviewDrivers {
		order, ok := l.canonical.Orders[orderID]
		switch {
		case !ok:
			l.endReviewDriver(orderID, "order gone")
		case order.Status.IsTerminal():
			l.endReviewDriver(orderID, "order "+string(order.Status))
		case sessionEnded(parked.session):
			delete(l.cooks.reviewDrivers, orderID)
			l.logger.Info("driver session kept open for review ended", "order", orderID, "session", parked.session.ID())
			l.emitEvent(ingest.EventDriverEnded, reducer.DriverSessionPayload{OrderID: orderID, SessionID: parked.session.ID()})
		}
	}
	for orderID := range l.cooks.driverSteers {
		if order, ok := l.canonical.Orders[orderID]; !ok || order.Status.IsTerminal() {
			delete(l.cooks.driverSteers, orderID)
		}
	}
}

// resumeReviewDriver runs the order's drive stage cand in its review
// driver, as the next round of its conversation: the session becomes the
// order's cook again and is sent the round's message. It reports false,
// doing nothing but forget it, when the review driver's session has ended;
// the stage then starts a new session.
func (l *Loop) resumeReviewDriver(ctx context.Context, cand dispatchCandidate, stage Stage, order Order, opts spawnOptions) (bool, error) {
	parked, ok := l.cooks.reviewDrivers[cand.OrderID]
	if !ok {
		return false, nil
	}
	delete(l.cooks.reviewDrivers, cand.OrderID)
	if sessionEnded(parked.session) {
		l.emitEvent(ingest.EventDriverEnded, reducer.DriverSessionPayload{OrderID: cand.OrderID, SessionID: parked.session.ID()})
		return false, nil
	}
	session := parked.session
	attemptID := dispatchAttemptID(cand.OrderID, cand.StageIndex, opts.attempt)
	l.emitEvent(ingest.EventDispatchRequested, map[string]any{
		"order_id":    cand.OrderID,
		"stage_index": cand.StageIndex,
		"attempt_id":  attemptID,
	})
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    cand.OrderID,
			stageIndex: cand.StageIndex,
			stage:      stage,
			plan:       order.Plan,
		},
		orderStatus:       order.Status,
		session:           session,
		worktreeName:      parked.worktreeName,
		worktreePath:      parked.worktreePath,
		attempt:           opts.attempt,
		generation:        l.nextDispatchGeneration(),
		displayName:       parked.displayName,
		dispatchedRuntime: parked.dispatchedRuntime,
	}
	l.trackCookStarted(cook)
	l.cooks.activeCooksByOrder[cand.OrderID] = cook
	l.startSessionWatcher(ctx, cook, false)
	l.emitEvent(ingest.EventDispatchCompleted, map[string]any{
		"order_id":      cand.OrderID,
		"stage_index":   cand.StageIndex,
		"attempt_id":    attemptID,
		"session_id":    session.ID(),
		"worktree_name": parked.worktreeName,
	})
	if err := l.writeProjectionState(); err != nil {
		l.logger.Warn("write projection after resuming the review driver failed", "order", cand.OrderID, "error", err)
	}

	message, steer := l.roundMessage(cand.OrderID, stage)
	if steer == nil || !steer.recorded {
		l.recordSteerPrompt(session.ID(), message)
	}
	l.sendToDriver(session, message)
	l.logger.Info("review driver took the order's next round", "order", cand.OrderID, "stage", cand.StageIndex, "session", session.ID())
	return true, nil
}

// roundMessage is what the driver is told when its order's drive stage at
// stage runs it again: the steer that sent the order back to work, with
// what it means, or else the stage's own prompt, such as a rework's or a
// re-prove's. The steer, if any, is taken and returned.
func (l *Loop) roundMessage(orderID string, stage Stage) (string, *driverSteer) {
	steer, ok := l.cooks.driverSteers[orderID]
	if ok {
		delete(l.cooks.driverSteers, orderID)
		round := 0
		if order := l.canonical.Orders[orderID]; order.Delivery != nil {
			round = order.Delivery.ReviewRound
		}
		return reviewSteerMessage(round, steer.message), steer
	}
	if prompt := strings.TrimSpace(stage.ExtraPrompt); prompt != "" {
		return prompt, nil
	}
	return "Your order is back in work for a new round. Read log.md, carry on, then run polaris order ready again.", nil
}

// reviewSteerMessage is a steer sent to the driver of an order in review,
// which opened review round round.
func reviewSteerMessage(round int, message string) string {
	return fmt.Sprintf("steer in review · round %d: the user sent your order back to work with this steer. "+
		"Apply it as a steer, prove what it changes, then run polaris order ready again.\n\n%s", round, strings.TrimSpace(message))
}

// sendToDriver sends message to a driver's session: at once when it is
// idle, else as a steer that interrupts its turn.
func (l *Loop) sendToDriver(session loopruntime.SessionHandle, message string) {
	controller := session.Controller()
	if !controller.Idle() {
		go l.steerLive(session.ID(), controller, message)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := controller.SendMessage(ctx, message); err != nil {
		l.logger.Warn("send to driver failed", "session", session.ID(), "error", err)
	}
}

// driverOrder returns the order a steer target names through its driver:
// the order's ID, its review driver's session or worktree name, or the
// session of its recorded driver.
func (l *Loop) driverOrder(target string) (string, bool) {
	if _, ok := l.canonical.Orders[target]; ok {
		return target, true
	}
	for orderID, parked := range l.cooks.reviewDrivers {
		if parked.session.ID() == target || parked.worktreeName == target {
			return orderID, true
		}
	}
	for orderID, order := range l.canonical.Orders {
		if order.Driver != nil && order.Driver.SessionID == target {
			return orderID, true
		}
	}
	return "", false
}

// steerOrderDriver steers the driver of the order target names when no
// running stage took the steer. It reports false when target names no
// order's driver. An order in review goes back to work with the steer; a
// done order's driver has ended, and any other order has no driver to
// reach until one runs.
func (l *Loop) steerOrderDriver(target, prompt string) (bool, error) {
	orderID, ok := l.driverOrder(target)
	if !ok {
		return false, nil
	}
	order := l.canonical.Orders[orderID]
	switch order.Status {
	case state.OrderCompleted, state.OrderCancelled:
		return true, fmt.Errorf("order %s is done; its driver session has ended", orderID)
	case state.OrderFailed:
		return true, fmt.Errorf("order %s failed; its driver session has ended", orderID)
	case state.OrderInReview:
		return true, l.steerInReview(order, prompt)
	}
	// A second steer before the round the first opened has started joins
	// it.
	if steer, ok := l.cooks.driverSteers[orderID]; ok && strings.TrimSpace(prompt) != "" {
		steer.message += "\n\n" + strings.TrimSpace(prompt)
		if parked, ok := l.cooks.reviewDrivers[orderID]; ok && steer.recorded {
			l.recordSteerPrompt(parked.session.ID(), prompt)
		}
		return true, nil
	}
	return true, fmt.Errorf("order %s is %s with no driver running; a steer reaches its driver while one runs or once the order is in review", orderID, order.Status)
}

// steerInReview sends an order in review back to work in a new review
// round with prompt, the user's steer, for its driver: the order gets a
// drive stage again, which runs in the review driver when its session is
// still open, and otherwise resumes the last driver's conversation in a new
// session. The steer shows in the open driver's feed at once.
func (l *Loop) steerInReview(order state.OrderNode, prompt string) error {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return fmt.Errorf("steer for order %s is empty", order.OrderID)
	}
	d := order.Delivery
	if d == nil {
		return fmt.Errorf("order %s has no delivery to send back to work", order.OrderID)
	}
	if d.ActionRequestedFor(d.ReviewRound) && d.ReviewAction.Action == state.ReviewActionClose {
		return fmt.Errorf("order %s is being closed; its driver takes no more steers", order.OrderID)
	}
	applied, err := l.emitOrderEventApplied(ingest.EventReviewSteered, reducer.ReviewSteeredPayload{
		OrderID: order.OrderID,
		Round:   d.ReviewRound,
		Message: prompt,
	})
	if err != nil {
		return err
	}
	if !applied {
		return fmt.Errorf("order %s has no stage to run its driver again", order.OrderID)
	}
	steer := &driverSteer{message: prompt}
	if parked, ok := l.cooks.reviewDrivers[order.OrderID]; ok && !sessionEnded(parked.session) {
		l.recordSteerPrompt(parked.session.ID(), prompt)
		steer.recorded = true
	}
	if l.cooks.driverSteers == nil {
		l.cooks.driverSteers = map[string]*driverSteer{}
	}
	l.cooks.driverSteers[order.OrderID] = steer
	l.logger.Info("driver steered in review; the order is back in work", "order", order.OrderID, "round", d.ReviewRound+1)
	return l.writeProjectionState()
}

// resumedDriverRequest makes req, a new driver session for an order whose
// drive stage a steer in review added, resume the last driver's Claude
// conversation with the steer, as reopening an agent does. With no Claude
// session to resume, the new driver starts afresh with its whole prompt and
// the steer.
func (l *Loop) resumedDriverRequest(orderID string, req loopruntime.DispatchRequest) loopruntime.DispatchRequest {
	steer, ok := l.cooks.driverSteers[orderID]
	if !ok {
		return req
	}
	order := l.canonical.Orders[orderID]
	round := 0
	if order.Delivery != nil {
		round = order.Delivery.ReviewRound
	}
	message := reviewSteerMessage(round, steer.message)
	last := ""
	if order.Driver != nil {
		last = order.Driver.SessionID
	}
	claudeID, err := dispatcher.ClaudeSessionID(l.runtimeDir, last)
	if last == "" || err != nil {
		l.logger.Warn("order's last driver has no claude session to resume; starting afresh", "order", orderID, "session", last, "error", err)
		req.Prompt += "\n\n" + message
		return req
	}
	req.ResumeSessionID = claudeID
	req.Prompt = message
	return req
}

// takeDriverSteer records the steer a new driver session of the order was
// started with in its feed, and forgets it.
func (l *Loop) takeDriverSteer(orderID, sessionID string) {
	steer, ok := l.cooks.driverSteers[orderID]
	if !ok {
		return
	}
	delete(l.cooks.driverSteers, orderID)
	if !steer.recorded {
		l.recordSteerPrompt(sessionID, steer.message)
	}
}

// reattachReviewDriver follows again, at startup, the order's driver that
// an earlier loop kept open for review, when its session still runs under
// its host. One with no host left is recorded as ended.
func (l *Loop) reattachReviewDriver(ctx context.Context, reattacher loopruntime.Reattacher, order state.OrderNode) {
	driver := order.Driver
	if driver == nil || !driver.Open || driver.SessionID == "" {
		return
	}
	if cook := l.cooks.activeCooksByOrder[order.OrderID]; cook != nil && cook.session.ID() == driver.SessionID {
		return
	}
	session, err := reattacher.Reattach(ctx, driver.SessionID)
	if err != nil {
		l.logger.Info("review driver session not reattached", "order", order.OrderID, "session", driver.SessionID, "reason", err)
		l.emitEvent(ingest.EventDriverEnded, reducer.DriverSessionPayload{OrderID: order.OrderID, SessionID: driver.SessionID})
		return
	}
	index, worktreeName := -1, ""
	for i, stage := range order.Stages {
		for _, attempt := range stage.Attempts {
			if attempt.SessionID == driver.SessionID {
				index, worktreeName = i, attempt.WorktreeName
			}
		}
	}
	var stage Stage
	view, ok := legacyOrderView(l.canonical, order.OrderID)
	if ok && index >= 0 && index < len(view.Stages) {
		stage = view.Stages[index]
	} else {
		stage = Stage{TaskKey: driveTaskKey}
	}
	worktreePath := l.projectDir
	if worktreeName != "" {
		worktreePath = l.worktreePath(worktreeName)
	}
	if l.cooks.reviewDrivers == nil {
		l.cooks.reviewDrivers = map[string]*cookHandle{}
	}
	l.cooks.reviewDrivers[order.OrderID] = &cookHandle{
		cookIdentity:      cookIdentity{orderID: order.OrderID, stageIndex: index, stage: stage, plan: view.Plan},
		orderStatus:       view.Status,
		session:           session,
		worktreeName:      worktreeName,
		worktreePath:      worktreePath,
		displayName:       stringx.KitchenName(session.ID()),
		dispatchedRuntime: "process",
	}
	l.logger.Info("review driver session reattached", "order", order.OrderID, "session", session.ID())
	l.recordReattached(order.OrderID, "driver in review", session.ID())
}
