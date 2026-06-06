package reducer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// StageResetPayload is the payload of a stage_reset event. Startup
// reconciliation emits it for a stage left dispatching or running by a
// previous process with no live session to adopt.
type StageResetPayload struct {
	OrderID    string `json:"order_id"`
	StageIndex int    `json:"stage_index"`
	Reason     string `json:"reason"`
}

// OrderArchivedPayload is the payload of an order_archived event. It removes
// a finished order, other than a delivery order, from canonical state.
type OrderArchivedPayload struct {
	OrderID string `json:"order_id"`
}

// reduceStageReset puts a dispatching or running stage back to pending and
// marks its in-flight attempt failed. The order returns to pending once no
// other stage is busy. Stages in any other status are left alone, so a
// re-applied event is a no-op.
func reduceStageReset(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload StageResetPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce stage_reset: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, stage, ok := current.LookupStage(orderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() {
		return current, nil, nil
	}
	if stage.Status != state.StageDispatching && stage.Status != state.StageRunning {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[orderID]
	stage = order.Stages[payload.StageIndex]
	stage.Status = state.StagePending
	if last := len(stage.Attempts) - 1; last >= 0 {
		attempt := &stage.Attempts[last]
		if attempt.Status == state.AttemptLaunching || attempt.Status == state.AttemptRunning {
			attempt.Status = state.AttemptFailed
			attempt.CompletedAt = event.Timestamp
			if strings.TrimSpace(attempt.Error) == "" {
				attempt.Error = strings.TrimSpace(payload.Reason)
			}
		}
	}
	order.Stages[payload.StageIndex] = stage
	if order.Status == state.OrderActive && !hasBusyStage(order) {
		order.Status = state.OrderPending
	}
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	// main moved while the reset stage ran; with no stage running now, the
	// rebase it was waiting for can start.
	if !owesRebase(order) {
		return next, nil, nil
	}
	effects := newEffectBatch(event)
	if err := effects.rebaseOrder(order, next.MainHeadSHA); err != nil {
		return current, nil, fmt.Errorf("reduce stage_reset rebase: %w", err)
	}
	return next, effects.effects, nil
}

// hasBusyStage reports whether any stage of order is dispatching, running or
// waiting in review.
func hasBusyStage(order state.OrderNode) bool {
	for _, stage := range order.Stages {
		switch stage.Status {
		case state.StageDispatching, state.StageRunning, state.StageReview:
			return true
		}
	}
	return false
}

// reduceOrderArchived deletes a terminal order and its pending review.
// Orders with a branch keep it, their PR and tracker link, so they are never
// archived; live orders are not archived either. A tracked order that never
// got a branch has nothing to keep and is archived like any other.
func reduceOrderArchived(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderArchivedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_archived: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, ok := current.Orders[orderID]
	if !ok || !order.Status.IsTerminal() || HasOrderBranch(order) {
		return current, nil, nil
	}

	next := current.Clone()
	delete(next.Orders, orderID)
	delete(next.PendingReviews, orderID)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}
