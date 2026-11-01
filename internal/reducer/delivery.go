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

// OrderBranchCreatedPayload is the payload of an order_branch_created event:
// the loop created the order's worktree on Branch, starting at BaseSHA.
type OrderBranchCreatedPayload struct {
	OrderID string `json:"order_id"`
	Branch  string `json:"branch"`
	BaseSHA string `json:"base_sha"`
}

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
	// HeadSHA is the PR's head on GitHub when it merged.
	HeadSHA string `json:"head_sha"`
}

// landMergedUntestedHead is the LastLandError of an order whose PR merged
// at a head other than the one Polaris last recorded and proved.
const landMergedUntestedHead = "merged_untested_head"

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

// ReviewApprovedExternalPayload is the payload of a review_approved_external
// event: the reviewer approved the order's PR in review round ReviewRound.
type ReviewApprovedExternalPayload struct {
	OrderID     string `json:"order_id"`
	ReviewRound int    `json:"review_round"`
	HeadSHA     string `json:"head_sha"`
}

// ReviewReworkExternalPayload is the payload of a review_rework_external
// event: the reviewer asked for changes in review round ReviewRound.
type ReviewReworkExternalPayload struct {
	OrderID         string `json:"order_id"`
	ReviewRound     int    `json:"review_round"`
	HeadSHA         string `json:"head_sha"`
	FeedbackSummary string `json:"feedback_summary"`
}

const (
	// trackerStateRework is the tracker state recorded when rework applies.
	trackerStateRework = "rework"
	// landOutcomeConflict is the land outcome that sends an order to a
	// resolve stage instead of back to review.
	landOutcomeConflict = "conflict"
)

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
		releaseSync(order)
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

// reduceOrderBranchCreated records the branch an order's stages commit to.
// It applies once: an order that already has a branch keeps it.
func reduceOrderBranchCreated(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderBranchCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_branch_created: %w", err)
	}
	branch := strings.TrimSpace(payload.Branch)
	baseSHA := strings.TrimSpace(payload.BaseSHA)
	order, ok := current.Orders[strings.TrimSpace(payload.OrderID)]
	if !ok || order.Status.IsTerminal() || branch == "" || baseSHA == "" {
		return current, nil, nil
	}
	if order.Delivery != nil && order.Delivery.Branch != "" {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	if order.Delivery == nil {
		order.Delivery = &state.OrderDeliveryNode{}
	}
	order.Delivery.Branch = branch
	order.Delivery.BaseSHA = baseSHA
	order.Delivery.HeadSHA = baseSHA
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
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

	effects := newEffectBatch(event)
	if err := effects.trackerLink(order); err != nil {
		return current, nil, fmt.Errorf("reduce pr_opened tracker link: %w", err)
	}
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce pr_opened tracker workpad: %w", err)
	}
	return next, effects.effects, nil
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

	// A running land stage performed the merge and completes; any other
	// unfinished stage is moot once the PR merged.
	next, order := closeDeliveryOrderMerged(current, order.OrderID, state.OrderCompleted, state.StageSkipped, true, event)
	// The merge answers any earlier land failure. It stands, but flag a head
	// nobody proved. HeadSHA stays the local one: GitHub observations never
	// set it.
	order.Delivery.LastLandError = ""
	if head := strings.TrimSpace(payload.HeadSHA); head != "" && head != order.Delivery.HeadSHA {
		order.Delivery.LastLandError = landMergedUntestedHead
	}
	next.Orders[order.OrderID] = order
	// Tracker and delivery effects run in separate lanes, so the Done
	// transition doesn't wait on branch cleanup, nor cleanup on Linear.
	effects := newEffectBatch(event)
	if err := effects.trackerTransition(order, tracker.IssueDone); err != nil {
		return current, nil, fmt.Errorf("reduce pr_merged tracker transition: %w", err)
	}
	if err := effects.deleteBranch(order); err != nil {
		return current, nil, fmt.Errorf("reduce pr_merged delete branch: %w", err)
	}
	return next, effects.effects, nil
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
	effects := newEffectBatch(event)
	if err := effects.trackerTransition(order, tracker.IssueCancelled); err != nil {
		return current, nil, fmt.Errorf("reduce pr_closed tracker transition: %w", err)
	}
	if err := effects.deleteBranch(order); err != nil {
		return current, nil, fmt.Errorf("reduce pr_closed delete branch: %w", err)
	}
	return next, effects.effects, nil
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
	// The issue is already cancelled, so only the workpad changes.
	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce issue_cancelled_external tracker workpad: %w", err)
	}
	if err := effects.closePR(order); err != nil {
		return current, nil, fmt.Errorf("reduce issue_cancelled_external close pr: %w", err)
	}
	if err := effects.deleteBranch(order); err != nil {
		return current, nil, fmt.Errorf("reduce issue_cancelled_external delete branch: %w", err)
	}
	return next, effects.effects, nil
}

// reviewingOrder returns the delivery order with orderID when it is in review
// for round. An event for an earlier round, or for an order that has left
// review, is stale.
func reviewingOrder(current state.State, orderID string, round int) (state.OrderNode, bool) {
	order, ok := liveDeliveryOrder(current, orderID)
	if !ok || order.Status != state.OrderInReview || order.Delivery.ReviewRound != round {
		return state.OrderNode{}, false
	}
	return order, true
}

// reduceReviewApprovedExternal starts landing an approved order by appending
// a land stage. The approval answers the land failure that reopened review,
// so LastLandError clears; a new land failure sets it again.
func reduceReviewApprovedExternal(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload ReviewApprovedExternalPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce review_approved_external: %w", err)
	}
	order, ok := reviewingOrder(current, payload.OrderID, payload.ReviewRound)
	// A held order has no published PR to land; it waits for the hold to
	// be released.
	if !ok || order.Delivery.HoldPR {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Stages = SynthesizeLand(order)
	order.Status = state.OrderLanding
	order.Delivery.LastLandError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce review_approved_external tracker workpad: %w", err)
	}
	return next, effects.effects, nil
}

// reduceReviewReworkExternal sends an order back to work for the next review
// round: a revise stage, then fresh proof.
func reduceReviewReworkExternal(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload ReviewReworkExternalPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce review_rework_external: %w", err)
	}
	order, ok := reviewingOrder(current, payload.OrderID, payload.ReviewRound)
	if !ok {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Stages = SynthesizeRework(order, payload.FeedbackSummary)
	order.Status = state.OrderActive
	order.Delivery.ReviewRound++
	order.Delivery.LastExternalState = trackerStateRework
	order.Delivery.LastExternalRound = payload.ReviewRound
	// The reviewer has answered the land failure that reopened review, so
	// the next round may auto-approve again.
	order.Delivery.LastLandError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce review_rework_external tracker workpad: %w", err)
	}
	return next, effects.effects, nil
}

// reduceLandFailed handles a failed land stage without failing the order. A
// rebase conflict appends a resolve stage and fresh proof. Any other outcome
// returns the order to review in a new round, so an approval left over from
// the old round can't start landing again.
func reduceLandFailed(current state.State, event ingest.StateEvent, payload orderStagePayload) (state.State, []Effect, error) {
	next := current.Clone()
	order := next.Orders[payload.OrderID]
	stage := order.Stages[payload.StageIndex]
	stage.Status = state.StageFailed
	finalizeAttempt(&stage, payload, event, state.AttemptFailed)
	settleStageAttempts(&stage, event.Timestamp)
	order.Stages[payload.StageIndex] = stage
	order.UpdatedAt = event.Timestamp
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	// land's rebase found every change already on the base branch.
	if base, ok := stageLandedUpstream(order.Delivery, payload.HeadSHA, payload.BaseSHA); ok {
		next.Orders[order.OrderID] = order
		return landedUpstream(next, order.OrderID, base, event)
	}
	outcome := stringx.Normalize(payload.LandOutcome)
	order.Delivery.LastLandError = stringx.FirstNonEmpty(outcome, payload.Error)
	// land may have rebased and pushed before failing: record the real head.
	moved := false
	if head := strings.TrimSpace(payload.HeadSHA); head != "" {
		moved = head != order.Delivery.HeadSHA
		recordStageBase(order.Delivery, head, payload.BaseSHA)
		order.Delivery.HeadSHA = head
	}
	effects := newEffectBatch(event)
	if outcome == landOutcomeConflict {
		order.Stages = SynthesizeResolve(order)
		order.Status = state.OrderActive
		next.Orders[order.OrderID] = order
		if err := effects.trackerWorkpad(order); err != nil {
			return current, nil, fmt.Errorf("reduce stage_failed tracker workpad: %w", err)
		}
		return next, effects.effects, nil
	}

	order.Delivery.ReviewRound++
	// A moved head makes the proof stale, as after a rebase: prove it again,
	// and the finished pipeline returns the order to review.
	if moved && hasStaleProof(order) {
		order.Stages = SynthesizeReprove(order)
		order.Status = state.OrderActive
		next.Orders[order.OrderID] = order
		if err := effects.trackerWorkpad(order); err != nil {
			return current, nil, fmt.Errorf("reduce stage_failed tracker workpad: %w", err)
		}
		if err := effects.leftReview(order); err != nil {
			return current, nil, fmt.Errorf("reduce stage_failed: %w", err)
		}
		return next, effects.effects, nil
	}
	order.Status = state.OrderInReview
	order.Delivery.ReviewRequestedAt = event.Timestamp
	next.Orders[order.OrderID] = order

	if err := effects.reviewReady(order); err != nil {
		return current, nil, fmt.Errorf("reduce stage_failed: %w", err)
	}
	return next, effects.effects, nil
}

// closeDeliveryOrder moves an order to a terminal status. Stages that have
// not finished take stageStatus, so none stays busy in a finished order, and
// no attempt stays running in a finished stage.
func closeDeliveryOrder(
	current state.State,
	orderID string,
	status state.OrderLifecycleStatus,
	stageStatus state.StageLifecycleStatus,
	event ingest.StateEvent,
) (state.State, state.OrderNode) {
	return closeDeliveryOrderMerged(current, orderID, status, stageStatus, false, event)
}

// closeDeliveryOrderMerged is closeDeliveryOrder for an order whose PR was
// merged. A land stage that is dispatching or running performed that merge,
// so it completes (and settleStageAttempts completes its attempts) instead of
// taking stageStatus.
func closeDeliveryOrderMerged(
	current state.State,
	orderID string,
	status state.OrderLifecycleStatus,
	stageStatus state.StageLifecycleStatus,
	merged bool,
	event ingest.StateEvent,
) (state.State, state.OrderNode) {
	next := current.Clone()
	order := next.Orders[orderID]
	for i := range order.Stages {
		stage := &order.Stages[i]
		if stage.Status.IsTerminal() {
			continue
		}
		if merged && stage.Kind == state.StageKindLand &&
			(stage.Status == state.StageRunning || stage.Status == state.StageDispatching) {
			stage.Status = state.StageCompleted
			continue
		}
		stage.Status = stageStatus
	}
	settleOrderAttempts(&order, event.Timestamp)
	order.Status = status
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, order
}

// deleteBranch plans deleting the order's branch and worktree. An order that
// never got a branch has nothing to delete.
func (b *effectBatch) deleteBranch(order state.OrderNode) error {
	if !HasOrderBranch(order) {
		return nil
	}
	return b.add(EffectDeleteBranch, DeleteBranchPayload{OrderID: order.OrderID, Branch: order.Delivery.Branch})
}

// HasOrderBranch reports whether the order has a branch of its own. A
// tracked order has a Delivery from creation but no branch until its first
// dispatch; until then there is nothing to keep, publish or delete. A
// blank branch name is no branch, as for state.OrderNode.HasDeliveryWork.
func HasOrderBranch(order state.OrderNode) bool {
	return order.Delivery != nil && strings.TrimSpace(order.Delivery.Branch) != ""
}
