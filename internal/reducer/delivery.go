package reducer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// PROpenedPayload is the payload of a pr_opened event.
type PROpenedPayload struct {
	OrderID  string `json:"order_id"`
	PRNumber int    `json:"pr_number"`
	PRURL    string `json:"pr_url"`
	Draft    bool   `json:"draft"`
}

// PRUpdatedPayload is the payload of a pr_updated event. It carries no head
// SHA: Delivery.HeadSHA is owned by local events.
type PRUpdatedPayload struct {
	OrderID  string `json:"order_id"`
	PRNumber int    `json:"pr_number"`
	Draft    bool   `json:"draft"`
}

// PRMergedPayload is the payload of a pr_merged event.
type PRMergedPayload struct {
	OrderID  string `json:"order_id"`
	PRNumber int    `json:"pr_number"`
	MergeSHA string `json:"merge_sha"`
}

// PRClosedPayload is the payload of a pr_closed event: the PR was closed
// without merging.
type PRClosedPayload struct {
	OrderID  string `json:"order_id"`
	PRNumber int    `json:"pr_number"`
}

// IssueCancelledExternalPayload is the payload of an issue_cancelled_external
// event: the order's tracker issue was cancelled outside Polaris.
type IssueCancelledExternalPayload struct {
	OrderID string `json:"order_id"`
}

// pipelineFinish is the outcome of an order whose stages are all terminal.
type pipelineFinish int

const (
	finishNone pipelineFinish = iota
	// finishCompleted means the order completed with no PR to review.
	finishCompleted
	// finishReview means the order moved to in_review and its PR must be
	// published.
	finishReview
	// finishLanding means a landing order waits for pr_merged.
	finishLanding
)

// finishPipeline settles an order whose stages are all terminal. A delivery
// order with commits on its branch goes to review, or keeps landing until
// pr_merged arrives; any other order completes.
func finishPipeline(order *state.OrderNode, event ingest.StateEvent) pipelineFinish {
	if !hasDeliveryChanges(order.Delivery) {
		order.Status = state.OrderCompleted
		return finishCompleted
	}
	if order.Status == state.OrderLanding {
		return finishLanding
	}
	order.Status = state.OrderInReview
	order.Delivery.ReviewRequestedAt = event.Timestamp
	return finishReview
}

func hasDeliveryChanges(delivery *state.OrderDeliveryNode) bool {
	return delivery != nil && delivery.Branch != "" && delivery.HeadSHA != delivery.BaseSHA
}

// activateOrder marks a pending order active. Other statuses are kept, so a
// landing order stays landing while its land stage runs.
func activateOrder(order *state.OrderNode) {
	if order.Status == state.OrderPending {
		order.Status = state.OrderActive
	}
}

// liveDeliveryOrder returns the non-terminal delivery order with orderID.
func liveDeliveryOrder(current state.State, orderID string) (state.OrderNode, bool) {
	order, ok := current.Orders[strings.TrimSpace(orderID)]
	if !ok || order.Status.IsTerminal() || order.Delivery == nil {
		return state.OrderNode{}, false
	}
	return order, true
}

// matchesPR reports whether prNumber names the order's known PR.
func matchesPR(order state.OrderNode, prNumber int) bool {
	return prNumber > 0 && order.Delivery.PRNumber == prNumber
}

func reducePROpened(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PROpenedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_opened: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || payload.PRNumber <= 0 || order.Delivery.PRNumber != 0 {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.PRNumber = payload.PRNumber
	order.Delivery.PRURL = strings.TrimSpace(payload.PRURL)
	order.Delivery.PRDraft = payload.Draft
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reducePRUpdated(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PRUpdatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_updated: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || !matchesPR(order, payload.PRNumber) || order.Delivery.PRDraft == payload.Draft {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.PRDraft = payload.Draft
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// reducePRMerged completes an order whose PR merged while it was in review or
// landing. An active order is still producing commits, so the event is
// ignored; the poller reports the merge again later.
func reducePRMerged(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PRMergedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_merged: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || !matchesPR(order, payload.PRNumber) {
		return current, nil, nil
	}
	if order.Status != state.OrderInReview && order.Status != state.OrderLanding {
		return current, nil, nil
	}

	// A land stage that has not reported yet is moot once the PR merged.
	next, order := closeDeliveryOrder(current, order.OrderID, state.OrderCompleted, state.StageSkipped, event)
	effect, err := makeEffect(event, 0, EffectDeleteBranch, deleteBranchPayload(order))
	if err != nil {
		return current, nil, fmt.Errorf("reduce pr_merged delete branch: %w", err)
	}
	return next, []Effect{effect}, nil
}

func reducePRClosed(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PRClosedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_closed: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || !matchesPR(order, payload.PRNumber) {
		return current, nil, nil
	}

	next, order := closeDeliveryOrder(current, order.OrderID, state.OrderCancelled, state.StageCancelled, event)
	effect, err := makeEffect(event, 0, EffectDeleteBranch, deleteBranchPayload(order))
	if err != nil {
		return current, nil, fmt.Errorf("reduce pr_closed delete branch: %w", err)
	}
	return next, []Effect{effect}, nil
}

// reduceIssueCancelledExternal cancels an order whose tracker issue was
// cancelled, closing its PR first when one exists.
func reduceIssueCancelledExternal(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload IssueCancelledExternalPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce issue_cancelled_external: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok {
		return current, nil, nil
	}

	next, order := closeDeliveryOrder(current, order.OrderID, state.OrderCancelled, state.StageCancelled, event)
	effects := make([]Effect, 0, 2)
	if order.Delivery.PRNumber > 0 {
		effect, err := makeEffect(event, len(effects), EffectGitHubClosePR, map[string]any{
			"order_id":  order.OrderID,
			"pr_number": order.Delivery.PRNumber,
		})
		if err != nil {
			return current, nil, fmt.Errorf("reduce issue_cancelled_external close pr: %w", err)
		}
		effects = append(effects, effect)
	}
	effect, err := makeEffect(event, len(effects), EffectDeleteBranch, deleteBranchPayload(order))
	if err != nil {
		return current, nil, fmt.Errorf("reduce issue_cancelled_external delete branch: %w", err)
	}
	return next, append(effects, effect), nil
}

// closeDeliveryOrder moves an order to a terminal status. Stages that have
// not finished take stageStatus, so none stays busy in a finished order.
func closeDeliveryOrder(
	current state.State,
	orderID string,
	status state.OrderLifecycleStatus,
	stageStatus state.StageLifecycleStatus,
	event ingest.StateEvent,
) (state.State, state.OrderNode) {
	next := current.Clone()
	order := next.Orders[orderID]
	for i := range order.Stages {
		if order.Stages[i].Status.IsTerminal() {
			continue
		}
		order.Stages[i].Status = stageStatus
		order.Stages[i].Merge = nil
	}
	order.Status = status
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	delete(next.PendingReviews, orderID)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, order
}

func deleteBranchPayload(order state.OrderNode) map[string]any {
	return map[string]any{
		"order_id": order.OrderID,
		"branch":   order.Delivery.Branch,
	}
}
