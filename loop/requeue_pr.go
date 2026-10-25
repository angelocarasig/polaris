package loop

import (
	"context"
	"fmt"
	"time"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// prStateTimeout bounds the GitHub read before a failed order is requeued.
const prStateTimeout = 30 * time.Second

// failedOrderPRState reads the PR of a failed order about to be requeued
// from GitHub, as order_created and order_requeued carry it:
// reducer.PRStateOpen, PRStateClosed or PRStateMerged. It is "" when there
// is nothing to read: the order is not failed, has no PR, or delivery to
// GitHub is off.
func (l *Loop) failedOrderPRState(order state.OrderNode) (string, error) {
	if order.Status != state.OrderFailed || order.Delivery == nil || order.Delivery.PRNumber <= 0 || l.deps.GitHub == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), prStateTimeout)
	defer cancel()
	pr, err := l.deps.GitHub.ViewPR(ctx, order.Delivery.PRNumber)
	if err != nil {
		return "", fmt.Errorf("read order %s's PR #%d on GitHub: %w", order.OrderID, order.Delivery.PRNumber, err)
	}
	switch pr.State {
	case github.PRStatusMerged:
		return reducer.PRStateMerged, nil
	case github.PRStatusClosed:
		return reducer.PRStateClosed, nil
	default:
		return reducer.PRStateOpen, nil
	}
}

// proposedOrderPRState is, for a proposed order whose ID is a failed
// order, its PR's state, or why the proposal is refused: its PR merged,
// so new work cannot run on it, or GitHub could not be read.
func (l *Loop) proposedOrderPRState(orderID string) (prState, refusal string) {
	existing, ok := l.canonical.Orders[orderID]
	if !ok || existing.Status != state.OrderFailed {
		return "", ""
	}
	prState, err := l.failedOrderPRState(existing)
	switch {
	case err != nil:
		return "", fmt.Sprintf("order %s could not be requeued: %v; it was not scheduled, propose it again", orderID, err)
	case prState == reducer.PRStateMerged:
		return "", fmt.Sprintf("order %s failed after its PR #%d merged on GitHub: new work on it needs an order with a new ID, so it was not scheduled", orderID, existing.Delivery.PRNumber)
	}
	return prState, ""
}
