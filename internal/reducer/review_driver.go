package reducer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// DriverSessionPayload is the payload of driver_parked and driver_ended:
// the order's driver session SessionID.
type DriverSessionPayload struct {
	OrderID   string `json:"order_id"`
	SessionID string `json:"session_id"`
}

// reduceDriverParked records that the ready driver's session is kept open
// while its order is in review. Only the driver that ran order ready can
// be parked, and only while its order is open.
func reduceDriverParked(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	return setDriverOpen(current, event, true)
}

// reduceDriverEnded records that the order's driver session ended, so a
// steer no longer reaches it. It applies to a finished order too: its
// driver is ended after the order is.
func reduceDriverEnded(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	return setDriverOpen(current, event, false)
}

func setDriverOpen(current state.State, event ingest.StateEvent, open bool) (state.State, []Effect, error) {
	var p DriverSessionPayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce %s: %w", event.Type, err)
	}
	order, ok := current.Orders[strings.TrimSpace(p.OrderID)]
	if !ok || order.Driver == nil || order.Driver.SessionID != strings.TrimSpace(p.SessionID) || order.Driver.Open == open {
		return current, nil, nil
	}
	if open && (order.Status.IsTerminal() || order.Driver.Status != state.AgentDone) {
		return current, nil, nil
	}
	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Driver.Open = open
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// ReviewSteeredPayload is the payload of review_steered: the user steered
// the driver of the order in review round Round with Message.
type ReviewSteeredPayload struct {
	OrderID string `json:"order_id"`
	Round   int    `json:"round"`
	Message string `json:"message"`
}

// reduceReviewSteered sends an order in review back to work for the next
// review round, as a rework does, on the user's steer: a drive stage (or
// the order's first work stage) carrying the steer, then fresh proof. No
// PR comment or tracker Rework is needed, so a held order with no PR can
// take one. The issue moves to In Progress until the finished round brings
// it back to review. A reviewer's close that stands is not undone.
func reduceReviewSteered(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var p ReviewSteeredPayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce review_steered: %w", err)
	}
	message := strings.TrimSpace(p.Message)
	order, ok := reviewingOrder(current, p.OrderID, p.Round)
	if !ok || message == "" || closeStands(order) {
		return current, nil, nil
	}
	if _, ok := reworkSource(order.Stages); !ok {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Stages = synthesizeRound(order, steerPrompt(order.Delivery.ReviewRound+1, message))
	order.Status = state.OrderActive
	voidReviewAction(&order)
	order.Delivery.ReviewRound++
	// The user answered the land failure that reopened review, if any.
	order.Delivery.LastLandError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce review_steered tracker workpad: %w", err)
	}
	if err := effects.leftReview(order); err != nil {
		return current, nil, fmt.Errorf("reduce review_steered: %w", err)
	}
	return next, effects.effects, nil
}

// steerPrompt is the extra prompt of the stage a steer in review adds.
func steerPrompt(round int, message string) string {
	prefix := fmt.Sprintf("steer in review · round %d · ", round)
	return strings.TrimSpace(prefix + truncateRunes(strings.Join(strings.Fields(message), " "), extraPromptMaxRunes-len([]rune(prefix))))
}

// IssueDoneExternalPayload is the payload of issue_done_external.
type IssueDoneExternalPayload struct {
	OrderID string `json:"order_id"`
}

// reduceIssueDoneExternal completes an order in review whose tracker issue
// was marked done outside Polaris while it has no PR, as a held order's
// owner does once the local work is taken. An order with a PR is done
// when its PR merges instead. The branch is kept: nothing on GitHub holds
// the work.
func reduceIssueDoneExternal(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var p IssueDoneExternalPayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce issue_done_external: %w", err)
	}
	order, ok := liveDeliveryOrder(current, p.OrderID)
	if !ok || order.Status != state.OrderInReview || order.Delivery.PRNumber > 0 {
		return current, nil, nil
	}
	next, order := closeDeliveryOrder(current, order.OrderID, state.OrderCompleted, state.StageSkipped, event)
	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce issue_done_external tracker workpad: %w", err)
	}
	return next, effects.effects, nil
}
