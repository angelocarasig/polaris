package reducer

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// MainAdvancedPayload is the payload of a main_advanced event: the delivery
// base branch has a new head on the remote.
type MainAdvancedPayload struct {
	NewBaseSHA string `json:"new_base_sha"`
	// ReplanOrderIDs are orders owing a rebase that the effect ledger has
	// no rebase_order for; their rebase is planned again.
	ReplanOrderIDs []string `json:"replan_order_ids"`
}

// RebaseOrderPayload is the payload of a rebase_order effect: rebase the
// order branch onto BaseSHA, the main head it was planned for, and push it
// with a lease on LeaseSHA, the commit the remote branch should be at.
type RebaseOrderPayload struct {
	OrderID  string `json:"order_id"`
	Branch   string `json:"branch"`
	BaseSHA  string `json:"base_sha"`
	LeaseSHA string `json:"lease_sha"`
	// Local keeps the rebased branch off the remote: the order is held
	// with no PR, so nothing of it is on GitHub.
	Local bool `json:"local"`
}

// RebaseCompletedPayload is the payload of a rebase_completed event: the
// order branch now sits on BaseSHA with head HeadSHA, and was pushed.
type RebaseCompletedPayload struct {
	OrderID string `json:"order_id"`
	BaseSHA string `json:"base_sha"`
	HeadSHA string `json:"head_sha"`
	// ProofStale says the order's registered proof is out of date at
	// HeadSHA: stamped at a commit whose diff to it changes code. A drive
	// order, which has no proof stages, re-proves on it.
	ProofStale bool `json:"proof_stale"`
}

// RebaseConflictedPayload is the payload of a rebase_conflicted event: the
// rebase onto BaseSHA stopped on a conflict and was aborted, leaving the
// branch as it was.
type RebaseConflictedPayload struct {
	OrderID string `json:"order_id"`
	BaseSHA string `json:"base_sha"`
}

// reduceMainAdvanced records a new main head and plans catching every open
// delivery order up with it:
//   - an order with a stage running, or a writer agent on its branch, is
//     marked SyncPending, and rebases when the stage completes or the writer
//     ends
//   - an order in review, or active or pending between stages, is marked
//     SyncPending and rebased now; dispatch waits for the result
//   - a landing order is left alone, because land rebases itself
//
// An order already on the new head, without a branch, or still owing an
// earlier rebase (whose result catches up with this head) plans nothing.
//
// ReplanOrderIDs names orders the loop found owing a rebase with none in
// the effect ledger (a follow-up lost to a crash). Each that still owes
// one, landing included, gets rebase_order again. A head already recorded
// with nothing to re-plan changes nothing.
func reduceMainAdvanced(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload MainAdvancedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce main_advanced: %w", err)
	}
	head := strings.TrimSpace(payload.NewBaseSHA)
	if head == "" {
		return current, nil, nil
	}
	moved := head != current.MainHeadSHA

	next := current.Clone()
	next.MainHeadSHA = head
	effects := newEffectBatch(event)
	if moved {
		// Sorted, so the planned effects don't depend on map order.
		ids := make([]string, 0, len(next.Orders))
		for id := range next.Orders {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			order := next.Orders[id]
			if !FollowsMain(order) || order.Delivery.BaseSHA == head || order.Delivery.SyncPending {
				continue
			}
			order.Delivery.SyncPending = true
			order.UpdatedAt = event.Timestamp
			next.Orders[id] = order
			if rebaseWaits(order) {
				continue
			}
			if err := effects.rebaseOrder(order, head); err != nil {
				return current, nil, fmt.Errorf("reduce main_advanced: %w", err)
			}
		}
	}
	replan := slices.Clone(payload.ReplanOrderIDs)
	slices.Sort(replan)
	for _, id := range slices.Compact(replan) {
		order, ok := current.Orders[strings.TrimSpace(id)]
		if !ok || !HasOrderBranch(order) || order.Status.IsTerminal() ||
			!order.Delivery.SyncPending || rebaseWaits(order) {
			continue
		}
		if err := effects.rebaseOrder(order, head); err != nil {
			return current, nil, fmt.Errorf("reduce main_advanced replan: %w", err)
		}
	}
	if !moved && len(effects.effects) == 0 {
		return current, nil, nil
	}
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, effects.effects, nil
}

// FollowsMain reports whether order is rebased when main moves: a live
// delivery order with a branch that is not landing.
func FollowsMain(order state.OrderNode) bool {
	return HasOrderBranch(order) && !order.Status.IsTerminal() && order.Status != state.OrderLanding
}

// owesRebase reports whether order was marked SyncPending while a stage or
// an order-branch writer ran and, now that none runs, must be rebased.
func owesRebase(order state.OrderNode) bool {
	return FollowsMain(order) && order.Delivery.SyncPending && !rebaseWaits(order)
}

// rebaseWaits reports whether a rebase of order must wait: a stage is busy
// in its worktree, or a writer agent works on its branch.
func rebaseWaits(order state.OrderNode) bool {
	_, writing := order.OrderBranchWriter()
	return hasBusyStage(order) || writing
}

// reduceRebaseCompleted records a rebased order branch and clears
// SyncPending, so dispatch continues. If main moved again while the rebase
// ran, the order is rebased onto the newer head first. A rebase that moved
// the head makes earlier proof stale: the proof stages run again, and an
// order in review goes back to active until fresh proof brings it back. An
// order whose stages had all finished while the rebase was owed settles
// its pipeline now.
func reduceRebaseCompleted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload RebaseCompletedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_completed: %w", err)
	}
	base := strings.TrimSpace(payload.BaseSHA)
	head := strings.TrimSpace(payload.HeadSHA)
	order, ok := syncingOrder(current, payload.OrderID)
	if !ok || base == "" || head == "" {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.UpdatedAt = event.Timestamp
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	effects := newEffectBatch(event)

	// Catch up first. The SHAs stay as they were, so the next result still
	// sees whether the head moved since the order last had proof; the lease
	// is the head this rebase pushed.
	if next.MainHeadSHA != "" && base != next.MainHeadSHA && order.Status != state.OrderLanding {
		next.Orders[order.OrderID] = order
		if err := effects.rebaseOrderLease(order, next.MainHeadSHA, head); err != nil {
			return current, nil, fmt.Errorf("reduce rebase_completed: %w", err)
		}
		return next, effects.effects, nil
	}

	// The SHAs are still those from before the rebase. Only an order that
	// had commits of its own, and has none left, landed upstream; one that
	// had made no commit yet simply moves to the new base.
	hadCommits := order.Delivery.HeadSHA != order.Delivery.BaseSHA
	if head == base && hadCommits {
		next.Orders[order.OrderID] = order
		return landedUpstream(next, order.OrderID, base, event)
	}

	moved := head != order.Delivery.HeadSHA
	prevBase, prevHead := order.Delivery.BaseSHA, order.Delivery.HeadSHA
	order.Delivery.BaseSHA = base
	order.Delivery.HeadSHA = head
	order.Delivery.SyncPending = false

	finish := finishNone
	backToWork := false
	switch {
	case order.Status == state.OrderLanding:
		// land rebases and re-checks itself.
	case closeStands(order):
		// The reviewer closed it: pr_closed cancels it, so nothing is
		// proved again and the issue stays Cancelled.
	case moved && (hasStaleProof(order) || payload.ProofStale && isDriveOrder(order) && !hasPendingDrive(order)):
		if isDriveOrder(order) {
			order.Stages = SynthesizeDriveReprove(order, base, prevBase, prevHead)
		} else {
			order.Stages = SynthesizeReprove(order)
		}
		if order.Status == state.OrderInReview {
			order.Status = state.OrderActive
			voidReviewAction(&order)
			backToWork = true
		}
	case order.Status != state.OrderInReview && allStagesTerminal(order):
		finish = finishPipeline(&order, event)
	}
	next.Orders[order.OrderID] = order

	if err := effects.pipelineFinished(order, finish); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_completed: %w", err)
	}
	if backToWork {
		if err := effects.leftReview(order); err != nil {
			return current, nil, fmt.Errorf("reduce rebase_completed: %w", err)
		}
	}
	return next, effects.effects, nil
}

// landedUpstreamComment is the PR comment left when a rebase finds the
// order's changes already on the base branch.
const landedUpstreamComment = "Polaris: the changes on this branch are already on the base branch (%s); closing."

// landedUpstream completes an order whose rebase left no commits of its own:
// its changes already landed on base. Its PR is commented on and closed,
// its branch deleted and its issue moved to Done.
func landedUpstream(current state.State, orderID, base string, event ingest.StateEvent) (state.State, []Effect, error) {
	next, order := closeDeliveryOrder(current, orderID, state.OrderCompleted, state.StageSkipped, event)
	order.Delivery.BaseSHA = base
	order.Delivery.HeadSHA = base
	next.Orders[orderID] = order

	effects := newEffectBatch(event)
	if order.Delivery.PRNumber > 0 {
		if err := effects.add(EffectGitHubPRComment, GitHubPRCommentPayload{
			OrderID:  orderID,
			PRNumber: order.Delivery.PRNumber,
			Body:     fmt.Sprintf(landedUpstreamComment, base),
		}); err != nil {
			return current, nil, fmt.Errorf("reduce rebase_completed comment: %w", err)
		}
	}
	if err := effects.closePR(order); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_completed close pr: %w", err)
	}
	if err := effects.deleteBranch(order); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_completed delete branch: %w", err)
	}
	if err := effects.trackerTransition(order, tracker.IssueDone); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_completed tracker transition: %w", err)
	}
	return next, effects.effects, nil
}

// leftReview plans moving the issue of an order that went from review back
// to work (a re-prove or a resolve) to In Progress. pr_published moves it
// back to In Review, so a Merging set meanwhile can't approve proof nobody
// has seen.
func (b *effectBatch) leftReview(order state.OrderNode) error {
	if err := b.trackerTransition(order, tracker.IssueInProgress); err != nil {
		return fmt.Errorf("tracker transition: %w", err)
	}
	return nil
}

// closeStands reports whether the reviewer closed the in-review order in its
// current round. The close's Cancelled and PR close are queued or done, and
// pr_closed cancels the order once the poller sees the PR closed. Until then
// a rebase must not send the order back to work: leftReview would queue In
// Progress behind Cancelled, and a re-prove or resolve session would start
// for an order being closed.
func closeStands(order state.OrderNode) bool {
	d := order.Delivery
	return order.Status == state.OrderInReview && d.ActionRequestedFor(d.ReviewRound) &&
		d.ReviewAction.Action == state.ReviewActionClose
}

// voidReviewAction forgets the reviewer's approve or rework in the current
// round when the order leaves review in that same round (a rebase sent it
// back to work) before the poller applied the action. leftReview's
// transition undoes the action's, and pr_published plans no In Review while
// an action stands for the round, so the reviewer acts again once the order
// is back in review; the next attempt's effect IDs keep that from counting
// as a repeat. A close always stands (see closeStands); the rebase reducers
// keep a closed order in review, so it never reaches here.
func voidReviewAction(order *state.OrderNode) {
	d := order.Delivery
	if !d.ActionRequestedFor(d.ReviewRound) || d.ReviewAction.Action == state.ReviewActionClose {
		return
	}
	d.ReviewAction = state.ReviewActionRequest{Round: d.ReviewAction.Round, Attempt: d.ReviewAction.Attempt + 1}
}

// reduceRebaseConflicted handles a rebase that stopped on a conflict. The
// order gets a resolve stage and fresh proof, and an order in review goes
// back to active. A landing order only clears SyncPending: land resolves
// conflicts itself. A report that arrives while a stage runs (dispatch
// holds SyncPending orders, so it should not) is ignored: SyncPending stays
// set, and the stage's completion or reset plans the rebase again.
func reduceRebaseConflicted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload RebaseConflictedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_conflicted: %w", err)
	}
	order, ok := syncingOrder(current, payload.OrderID)
	if !ok || hasBusyStage(order) {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.SyncPending = false
	order.UpdatedAt = event.Timestamp
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	// land resolves conflicts itself, and an order the reviewer closed is
	// cancelled by pr_closed instead of being resolved.
	if order.Status == state.OrderLanding || closeStands(order) {
		next.Orders[order.OrderID] = order
		return next, nil, nil
	}
	order.Stages = SynthesizeResolve(order)
	backToWork := order.Status == state.OrderInReview
	if backToWork {
		order.Status = state.OrderActive
		voidReviewAction(&order)
	}
	next.Orders[order.OrderID] = order

	effects := newEffectBatch(event)
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce rebase_conflicted tracker workpad: %w", err)
	}
	if backToWork {
		if err := effects.leftReview(order); err != nil {
			return current, nil, fmt.Errorf("reduce rebase_conflicted: %w", err)
		}
	}
	return next, effects.effects, nil
}

// fullCommitSHA matches a full SHA-1 or SHA-256 commit name, as git
// merge-base prints it.
var fullCommitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// stageLandedUpstream reports whether a stage left a branch that had commits
// of its own at base with none left: an agent's rebase (resolve, or land
// before it failed) found every change already on the base branch. It
// returns the base, which the caller hands to landedUpstream.
func stageLandedUpstream(delivery *state.OrderDeliveryNode, head, base string) (string, bool) {
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if delivery == nil || !fullCommitSHA.MatchString(base) || base != head {
		return "", false
	}
	return base, hasDeliveryChanges(delivery)
}

// recordStageBase moves the order's BaseSHA to base, the commit a stage left
// the branch on (an agent rebased it), before HeadSHA becomes head. A base
// that is not a full hex SHA is ignored. So is one equal to head on a branch
// that had commits of its own: the rebase dropped them all, and the caller
// closes the order with landedUpstream instead (see stageLandedUpstream).
func recordStageBase(delivery *state.OrderDeliveryNode, head, base string) {
	base = strings.TrimSpace(base)
	if delivery == nil || !fullCommitSHA.MatchString(base) {
		return
	}
	if base == head && hasDeliveryChanges(delivery) {
		return
	}
	delivery.BaseSHA = base
}

// releaseSync clears SyncPending. A terminal order owes no rebase, and a
// requeued one resumes on its branch as it stands.
func releaseSync(order *state.OrderNode) {
	if order.Delivery != nil {
		order.Delivery.SyncPending = false
	}
}

// syncingOrder returns the live delivery order with orderID while it owes a
// rebase. A rebase result for any other order is stale.
func syncingOrder(current state.State, orderID string) (state.OrderNode, bool) {
	order, ok := liveDeliveryOrder(current, orderID)
	if !ok || !order.Delivery.SyncPending {
		return state.OrderNode{}, false
	}
	return order, true
}

// recordRebaseFailure clears SyncPending on an order whose rebase_order
// failed for good, so dispatch is not held forever. The order continues on
// its branch as it stands; land rebases it later. An order whose stages had
// all finished while the rebase was owed settles its pipeline now.
func recordRebaseFailure(current state.State, payload EffectFailedPayload, event ingest.StateEvent) (state.State, []Effect, error) {
	if !payload.RetryAt.IsZero() || payload.Type != EffectRebaseOrder {
		return current, nil, nil
	}
	order, ok := syncingOrder(current, payload.OrderID)
	if !ok {
		return current, nil, nil
	}
	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.SyncPending = false
	finish := finishNone
	if order.Status != state.OrderInReview && order.Status != state.OrderLanding && allStagesTerminal(order) {
		finish = finishPipeline(&order, event)
	}
	next.Orders[order.OrderID] = order
	if finish == finishNone {
		return next, nil, nil
	}
	effects := newEffectBatch(event)
	if err := effects.pipelineFinished(order, finish); err != nil {
		return current, nil, fmt.Errorf("reduce effect_failed: %w", err)
	}
	return next, effects.effects, nil
}

// hasStaleProof reports whether order has finished proof and none still to
// run: proof a rebase has made out of date.
func hasStaleProof(order state.OrderNode) bool {
	done := false
	for _, stage := range order.Stages {
		if stage.Kind != state.StageKindProof {
			continue
		}
		if !stage.Status.IsTerminal() {
			return false
		}
		if stage.Status == state.StageCompleted {
			done = true
		}
	}
	return done
}

// rebaseOrder plans rebasing the order branch onto base.
// The push's lease is the order's recorded head: the commit its remote
// branch has when every stage commit was pushed.
func (b *effectBatch) rebaseOrder(order state.OrderNode, base string) error {
	return b.rebaseOrderLease(order, base, order.Delivery.HeadSHA)
}

// rebaseOrderLease plans rebasing the order branch onto base, pushing only
// while the remote branch is at lease.
func (b *effectBatch) rebaseOrderLease(order state.OrderNode, base, lease string) error {
	return b.add(EffectRebaseOrder, RebaseOrderPayload{
		OrderID:  order.OrderID,
		Branch:   order.Delivery.Branch,
		BaseSHA:  base,
		LeaseSHA: lease,
		Local:    order.Delivery.Offline(),
	})
}
