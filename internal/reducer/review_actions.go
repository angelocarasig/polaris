package reducer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/tracker"
)

// ReviewActionRequestedPayload is the payload of a review_action_requested
// event: the reviewer chose Action for the order in review round Round.
// Comment is the rework feedback posted on the PR.
type ReviewActionRequestedPayload struct {
	OrderID string             `json:"order_id"`
	Action  state.ReviewAction `json:"action"`
	Round   int                `json:"round"`
	Comment string             `json:"comment,omitempty"`
}

// PublishRetryRequestedPayload is the payload of a publish_retry_requested
// event.
type PublishRetryRequestedPayload struct {
	OrderID string `json:"order_id"`
}

// reduceReviewActionRequested sends a reviewer's decision to the tracker and
// GitHub. The order itself does not change status here: the poller observes
// the tracker state the effects set and emits review_approved_external,
// review_rework_external or the close events, so there is one path into
// each transition.
//
// One action applies per review round. A repeat in the same round changes
// nothing, and its effects carry IDs the ledger already holds. An action
// whose effect failed for good no longer counts, so the reviewer may act
// again; the retry's effects take the next attempt's IDs.
func reduceReviewActionRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload ReviewActionRequestedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce review_action_requested: %w", err)
	}
	comment := strings.TrimSpace(payload.Comment)
	if !payload.Action.Valid() || (payload.Action == state.ReviewActionRework && comment == "") {
		return current, nil, nil
	}
	order, ok := reviewingOrder(current, payload.OrderID, payload.Round)
	if !ok || order.Delivery.ActionRequestedFor(payload.Round) {
		return current, nil, nil
	}
	// Rework moves the issue only once the comment is on the PR, so with
	// no PR to comment on it could never complete.
	if payload.Action == state.ReviewActionRework && order.Delivery.PRNumber <= 0 {
		return current, nil, nil
	}
	// Approving lands the PR, and a held order's PR is not published.
	if payload.Action == state.ReviewActionApprove && order.Delivery.HoldPR {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	attempt := 0
	if prior := order.Delivery.ReviewAction; prior.Round == payload.Round {
		attempt = prior.Attempt
	}
	request := state.ReviewActionRequest{Action: payload.Action, Round: payload.Round, Attempt: attempt}
	order.Delivery.ReviewAction = request
	order.Delivery.LastReviewActionError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newKeyedEffectBatch(event, reviewRequestKey(order.OrderID, request))
	var err error
	switch payload.Action {
	case state.ReviewActionApprove:
		err = effects.trackerTransition(order, tracker.IssueMerging)
	case state.ReviewActionRework:
		// Only the comment: the Rework transition is planned when the
		// comment is posted (review_comment_posted), so the poller never
		// sees Rework without the reviewer's feedback on the PR.
		err = effects.prComment(order, comment)
	case state.ReviewActionClose:
		if err = effects.trackerTransition(order, tracker.IssueCancelled); err == nil {
			err = effects.closePR(order)
		}
	}
	if err != nil {
		return current, nil, fmt.Errorf("reduce review_action_requested %s: %w", payload.Action, err)
	}
	return next, effects.effects, nil
}

// ReviewActionEffectKey is the effect ID prefix of a review action:
// "<action>:<order>:<round>" for the first attempt in a round, with
// ":retry<n>" appended for later attempts.
func ReviewActionEffectKey(action state.ReviewAction, orderID string, round, attempt int) string {
	key := string(action) + ":" + orderID + ":" + strconv.Itoa(round)
	if attempt > 0 {
		key += ":retry" + strconv.Itoa(attempt)
	}
	return key
}

func reviewRequestKey(orderID string, request state.ReviewActionRequest) string {
	return ReviewActionEffectKey(request.Action, orderID, request.Round, request.Attempt)
}

// prComment plans posting body on the order's PR as the reviewer's rework
// feedback for the current round.
func (b *effectBatch) prComment(order state.OrderNode, body string) error {
	return b.add(EffectGitHubPRComment, GitHubPRCommentPayload{
		OrderID:     order.OrderID,
		PRNumber:    order.Delivery.PRNumber,
		Body:        body,
		ReviewRound: order.Delivery.ReviewRound,
	})
}

// ReviewCommentPostedPayload is the payload of a review_comment_posted
// event, github_pr_comment's follow-up: the reviewer's rework comment for
// ReviewRound is on the PR.
type ReviewCommentPostedPayload struct {
	OrderID     string `json:"order_id"`
	ReviewRound int    `json:"review_round"`
}

// reduceReviewCommentPosted moves the issue to Rework once the reviewer's
// comment is on the PR. It applies only while the rework it belongs to is
// still the round's request.
func reduceReviewCommentPosted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload ReviewCommentPostedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce review_comment_posted: %w", err)
	}
	order, ok := reviewingOrder(current, payload.OrderID, payload.ReviewRound)
	if !ok || !order.Delivery.ActionRequestedFor(payload.ReviewRound) ||
		order.Delivery.ReviewAction.Action != state.ReviewActionRework {
		return current, nil, nil
	}
	next := withLastEventID(current, event)
	effects := newKeyedEffectBatch(event, reviewRequestKey(order.OrderID, order.Delivery.ReviewAction))
	if err := effects.trackerTransition(order, tracker.IssueRework); err != nil {
		return current, nil, fmt.Errorf("reduce review_comment_posted: %w", err)
	}
	return next, effects.effects, nil
}

// recordReviewActionFailure releases a round whose review action had an
// effect fail for good: the action no longer counts as requested, so the
// header stops waiting and the reviewer can try again, and the error is
// kept for the header to show.
func recordReviewActionFailure(current state.State, payload EffectFailedPayload) state.State {
	if !payload.RetryAt.IsZero() {
		return current
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || order.Delivery.ReviewAction.Action == "" {
		return current
	}
	request := order.Delivery.ReviewAction
	if !strings.HasPrefix(payload.EffectID, reviewRequestKey(order.OrderID, request)+":") {
		return current
	}
	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.ReviewAction = state.ReviewActionRequest{Round: request.Round, Attempt: request.Attempt + 1}
	order.Delivery.LastReviewActionError = string(request.Action) + ": " +
		stringx.FirstNonEmpty(strings.TrimSpace(payload.Error), "effect failed")
	next.Orders[order.OrderID] = order
	return next
}

// reducePublishRetryRequested re-plans publish_pr for an order in review
// whose last publish failed for good. Clearing the error makes a repeat
// request a no-op; a publish that fails again records a new one.
func reducePublishRetryRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PublishRetryRequestedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce publish_retry_requested: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || order.Status != state.OrderInReview || order.Delivery.LastPublishError == "" || order.Delivery.HoldPR {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.LastPublishError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.publishPR(order); err != nil {
		return current, nil, fmt.Errorf("reduce publish_retry_requested: %w", err)
	}
	return next, effects.effects, nil
}

// PRHoldSetPayload is the payload of a pr_hold_set event: the user turned
// the order's PR hold on or off.
type PRHoldSetPayload struct {
	OrderID string `json:"order_id"`
	Hold    bool   `json:"hold"`
}

// reducePRHoldSet turns an order's PR hold on or off. A hold applies only
// until the PR is published, so it can't be set on a published PR or a
// landing order. Releasing it raises the PR as if the hold had never been
// on: an order in review publishes, and an order with stage commits opens
// its draft PR.
func reducePRHoldSet(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PRHoldSetPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_hold_set: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok || order.Delivery.HoldPR == payload.Hold {
		return current, nil, nil
	}
	if payload.Hold && !CanHoldPR(order) {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.HoldPR = payload.Hold
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if !payload.Hold {
		var err error
		switch {
		case order.Status == state.OrderInReview:
			order.Delivery.LastPublishError = ""
			err = effects.publishPR(order)
		case order.Delivery.HeadSHA != "" && order.Delivery.HeadSHA != order.Delivery.BaseSHA:
			err = effects.pushStageCommit(order)
		}
		if err != nil {
			return current, nil, fmt.Errorf("reduce pr_hold_set: %w", err)
		}
	}
	return next, effects.effects, nil
}

// CanHoldPR reports whether the order's PR may still be held: it is live,
// not landing, and its PR, if any, is still a draft.
func CanHoldPR(order state.OrderNode) bool {
	d := order.Delivery
	if d == nil || order.Status.IsTerminal() || order.Status == state.OrderLanding {
		return false
	}
	return d.PRNumber <= 0 || d.PRDraft
}
