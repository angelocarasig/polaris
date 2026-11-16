package loop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// controlReviewAction queues a reviewer's Approve, Request changes or Close
// for an order in review. It emits review_action_requested; the reducer
// plans the tracker and GitHub effects, and the poller later observes their
// result and moves the order. The ack therefore means "queued".
//
// cmd.Value, when set, is the review round the reviewer was looking at, so a
// click on a page that predates a new round can't decide that round.
// cmd.Prompt is the rework comment. A rework of an order with no PR, such
// as a held one, steers its driver with the comment instead (steerInReview),
// and a close ends the driver kept open for review.
func (l *Loop) controlReviewAction(cmd ControlCommand, action state.ReviewAction) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("review %s: order ID empty", action)
	}
	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	if order.Status != state.OrderInReview || order.Delivery == nil {
		return fmt.Errorf("order %q not in review (status %s)", orderID, order.Status)
	}
	delivery := order.Delivery
	round := delivery.ReviewRound
	if raw := strings.TrimSpace(cmd.Value); raw != "" {
		seen, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("review %s: review round %q unreadable", action, raw)
		}
		if seen != round {
			return fmt.Errorf("order %q review round %d no longer current (now %d)", orderID, seen, round)
		}
	}
	if prior := delivery.ReviewAction; delivery.ActionRequestedFor(round) {
		if prior.Action == action {
			// Already queued for this round: nothing more to do.
			return nil
		}
		return fmt.Errorf("order %q review round %d already has %s requested", orderID, round, prior.Action)
	}
	comment := strings.TrimSpace(cmd.Prompt)
	hasTracker := strings.TrimSpace(delivery.Tracker.Key) != ""
	switch action {
	case state.ReviewActionApprove:
		if !hasTracker {
			return fmt.Errorf("order %q has no tracker issue to approve", orderID)
		}
		if delivery.HoldPR {
			return fmt.Errorf("order %q PR is held; raise it before approving", orderID)
		}
	case state.ReviewActionRework:
		if comment == "" {
			return fmt.Errorf("review rework: comment empty")
		}
		// With no PR to comment on, as when it is held, the comment goes
		// to the driver as a steer.
		if delivery.PRNumber <= 0 {
			return l.steerInReview(order, comment)
		}
		if !hasTracker {
			return fmt.Errorf("order %q has no tracker issue to send back", orderID)
		}
	case state.ReviewActionClose:
		if !hasTracker && delivery.PRNumber <= 0 {
			return fmt.Errorf("order %q has no tracker issue or PR to close", orderID)
		}
	}
	if err := l.emitOrderEvent(ingest.EventReviewActionRequested, reducer.ReviewActionRequestedPayload{
		OrderID: orderID,
		Action:  action,
		Round:   round,
		Comment: comment,
	}); err != nil {
		return err
	}
	if action == state.ReviewActionClose {
		l.endReviewDriver(orderID, "order closed in review")
	}
	return l.writeProjectionState()
}

// controlRetryPublish re-plans publish_pr for an order in review whose last
// publish failed for good.
func (l *Loop) controlRetryPublish(orderID string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("retry-publish: order ID empty")
	}
	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	if order.Status != state.OrderInReview || order.Delivery == nil {
		return fmt.Errorf("order %q not in review (status %s)", orderID, order.Status)
	}
	if order.Delivery.LastPublishError == "" {
		return fmt.Errorf("order %q has no failed publish to retry", orderID)
	}
	if err := l.emitOrderEvent(ingest.EventPublishRetryRequested, reducer.PublishRetryRequestedPayload{
		OrderID: orderID,
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlPRHold turns an order's PR hold on (cmd.Value "on") or off
// ("off"). Turning it off raises the PR: an order in review publishes, and
// an order mid-pipeline opens its draft PR.
func (l *Loop) controlPRHold(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("pr-hold: order ID empty")
	}
	var hold bool
	switch strings.TrimSpace(cmd.Value) {
	case "on":
		hold = true
	case "off":
	default:
		return fmt.Errorf("pr-hold: value %q is neither on nor off", cmd.Value)
	}
	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	if order.Delivery == nil || order.Status.IsTerminal() {
		return fmt.Errorf("order %q has no PR to hold (status %s)", orderID, order.Status)
	}
	if hold && !reducer.CanHoldPR(order) {
		return fmt.Errorf("order %q PR already raised", orderID)
	}
	if err := l.emitOrderEvent(ingest.EventPRHoldSet, reducer.PRHoldSetPayload{
		OrderID: orderID,
		Hold:    hold,
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}
