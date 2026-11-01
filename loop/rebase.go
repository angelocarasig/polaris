package loop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/worktree"
)

// deliveryOutcomeConflict means the rebase stopped on a conflict and was
// aborted, leaving the branch as it was.
const deliveryOutcomeConflict = "conflict"

// errNoDeliveryRemote fails a rebase planned while GitHub delivery was on
// for a loop that now runs without it: there is no remote to fetch from or
// push to.
var errNoDeliveryRemote = errors.New("rebase has no delivery remote: GitHub delivery is off")

// rebaseOrder catches an order branch up with a new main head: it fetches
// the base branch, rebases the order's worktree onto the payload's commit
// (recreating the worktree from the branch if it was removed, and aborting
// a rebase an interrupted run left behind) and pushes with a lease on the
// planned commit. A conflict is aborted and reported as rebase_conflicted.
// The 5-minute effect timeout bounds the rebase too. The
// dispatcher holds the order while this runs, so no stage shares the
// worktree with it. Running it again after a crash is safe: a branch
// already on the commit rebases to itself.
func (d *deliveryEffects) rebaseOrder(ctx context.Context, effect reducer.Effect) EffectResult {
	var payload reducer.RebaseOrderPayload
	if err := decodeEffect(effect, &payload); err != nil {
		return effectFailed(err)
	}
	branch := strings.TrimSpace(payload.Branch)
	base := strings.TrimSpace(payload.BaseSHA)
	if branch == "" || base == "" {
		return effectFailed(errors.New("rebase_order payload has no branch or base"))
	}
	if d.github == nil {
		return effectFailed(errNoDeliveryRemote)
	}
	if d.worktree == nil {
		return effectFailed(errors.New("rebase has no worktree manager"))
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()

	if err := d.fetchBase(ctx); err != nil {
		return effectFailed(fmt.Errorf("fetch base: %w", err))
	}
	name := orderWorktreeName(payload.OrderID)
	if err := d.ensureOrderWorktree(name, branch); err != nil {
		return effectFailed(err)
	}
	result, err := d.worktree.Rebase(ctx, name, base)
	var conflict *worktree.MergeConflictError
	if errors.As(err, &conflict) {
		return effectDone(deliveryOutcomeConflict, followUpEvent(ingest.EventRebaseConflicted, reducer.RebaseConflictedPayload{
			OrderID: payload.OrderID,
			BaseSHA: base,
		}))
	}
	if err != nil {
		return effectFailed(err)
	}
	// Stage completion already removed attribution, and a rebase keeps
	// messages, so this is normally a no-op. It covers branches whose
	// commits predate the policy. Only messages change, so the rebased
	// tree, and the proof diffed against it, stay as they are.
	// A worktree with another branch checked out is never rewritten.
	sanitized, err := d.worktree.SanitizeMessages(name, branch, base)
	if err != nil && !errors.Is(err, worktree.ErrBranchMismatch) {
		return effectFailed(fmt.Errorf("rebase %s: %w", branch, err))
	}
	if head := strings.TrimSpace(sanitized.Head); err == nil && head != "" {
		result.Head = head
	}
	if !payload.Local {
		if err := d.pushRebased(ctx, branch, result, strings.TrimSpace(payload.LeaseSHA)); err != nil {
			return effectFailed(err)
		}
	}
	return effectDone(deliveryOutcomeApplied, followUpEvent(ingest.EventRebaseCompleted, reducer.RebaseCompletedPayload{
		OrderID:    payload.OrderID,
		BaseSHA:    base,
		HeadSHA:    result.Head,
		ProofStale: d.proofStale(payload.OrderID, result.Head),
	}))
}

// proofStale reports whether a current proof item of the order is out of
// date at head, by the rules the review page shows: proof.Superseded drops
// the items a later run of their kind and stage replaced, and proof.Stale
// judges the rest by their kind. Stage starts are not known here, so only a later run's
// commit supersedes an item. An unreadable manifest counts as no proof.
func (d *deliveryEffects) proofStale(orderID, head string) bool {
	dir, err := d.layout.ProofState(orderID)
	if err != nil {
		return false
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return false
	}
	superseded := proof.Superseded(manifest.Items, nil)
	for i, item := range manifest.Items {
		if superseded[i] {
			continue
		}
		if stale, _ := proof.Stale(d.layout.State, item.Kind, item.SHA, head); stale {
			return true
		}
	}
	return false
}

// pushRebased force-pushes the rebased branch with a lease on the commit the
// remote branch should be at: the planned lease, else the head before the
// rebase. A remote at the head before the rebase is at our own commit (an
// earlier rebase pushed it, then crashed before its result applied), so it
// is leased there instead. A remote without the branch is leased as absent,
// and a remote already at the rebased head needs no push.
func (d *deliveryEffects) pushRebased(ctx context.Context, branch string, result worktree.RebaseResult, lease string) error {
	remote, err := d.github.RemoteHead(ctx, branch)
	expect := lease
	if expect == "" {
		expect = result.Before
	}
	switch {
	case errors.Is(err, github.ErrRemoteRefNotFound):
		expect = ""
	case err != nil:
		return fmt.Errorf("read remote %s: %w", branch, err)
	case remote == result.Head:
		return nil
	case remote == result.Before:
		expect = result.Before
	}
	if err := d.github.PushLease(ctx, branch, expect); err != nil {
		return fmt.Errorf("push %s: %w", branch, err)
	}
	return nil
}

// fetchBase fetches the base branch. Rebases of different orders run at
// once; their fetches update the same remote-tracking ref, so they take
// turns.
func (d *deliveryEffects) fetchBase(ctx context.Context) error {
	d.fetchMu.Lock()
	defer d.fetchMu.Unlock()
	return d.github.Fetch(ctx, d.base)
}

// ensureOrderWorktree recreates the order's worktree from its branch when
// the worktree was removed. A missing branch is an error: creating one would
// start the order over from main.
func (d *deliveryEffects) ensureOrderWorktree(name, branch string) error {
	if _, err := d.worktree.Head(name); err == nil {
		return nil
	}
	if !d.worktree.BranchExists(branch) {
		return fmt.Errorf("order branch %s not found", branch)
	}
	if err := d.worktree.Create(name, worktree.CreateOpts{Branch: branch}); err != nil {
		return fmt.Errorf("recreate worktree %s from %s: %w", name, branch, err)
	}
	return nil
}

// stageBase returns the base a delivery order's branch moved to during a
// stage, or "" when it did not move. An agent may rebase the branch itself
// (resolve always does, land before it fails), so the recorded base is
// re-read from git: the merge base of the branch and the remote-tracking
// delivery base, which is what GitHub diffs the PR against. Nothing is
// fetched here; an agent that rebased fetched the commit it rebased onto.
//
// The base only moves forward: a merge base that does not descend from the
// recorded base (local main was ahead of the remote when the branch was
// cut) is ignored, so commits the order did not make never count as its
// changes.
func (l *Loop) stageBase(cook *cookHandle) string {
	name := strings.TrimSpace(cook.worktreeName)
	order, ok := l.canonical.Orders[cook.orderID]
	if !ok || name == "" || l.deps.Worktree == nil || order.Delivery == nil {
		return ""
	}
	current := strings.TrimSpace(order.Delivery.BaseSHA)
	remote := strings.TrimSpace(l.config.GitHub.Remote)
	base := strings.TrimSpace(l.config.GitHub.Base)
	if current == "" || remote == "" || base == "" {
		return ""
	}
	upstream := "refs/remotes/" + remote + "/" + base
	mergeBase, err := l.deps.Worktree.MergeBase(name, upstream)
	if err != nil {
		l.logger.Debug("read stage base", "order", cook.orderID, "worktree", name, "upstream", upstream, "err", err)
		return ""
	}
	if mergeBase == current {
		return ""
	}
	forward, err := l.deps.Worktree.IsAncestor(name, current, mergeBase)
	if err != nil {
		l.logger.Warn("check stage base", "order", cook.orderID, "worktree", name, "err", err)
		return ""
	}
	if !forward {
		return ""
	}
	return mergeBase
}

// lostRebases returns the orders owing a rebase that the effect ledger has
// no pending or running rebase_order for: their follow-up was lost, say to
// a crash between the effect finishing and its result applying. The
// reducer re-plans the ones with no stage running.
func (l *Loop) lostRebases() []string {
	queued := map[string]bool{}
	if l.effectLedger != nil {
		for _, record := range l.effectLedger.All() {
			if record.Effect.Type != reducer.EffectRebaseOrder {
				continue
			}
			if record.Status == reducer.EffectLedgerPending || record.Status == reducer.EffectLedgerRunning {
				queued[effectOrderID(record.Effect)] = true
			}
		}
	}
	var lost []string
	for id, order := range l.canonical.Orders {
		if order.Delivery != nil && order.Delivery.SyncPending && !order.Status.IsTerminal() && !queued[id] {
			lost = append(lost, id)
		}
	}
	slices.Sort(lost)
	return lost
}

// replanLostRebases plans the rebases lost from the effect ledger again, at
// the recorded main head. The loop runs it on restore.
func (l *Loop) replanLostRebases() error {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	lost := l.lostRebases()
	if len(lost) == 0 || l.canonical.MainHeadSHA == "" {
		return nil
	}
	applied, err := l.emitOrderEventApplied(ingest.EventMainAdvanced, reducer.MainAdvancedPayload{
		NewBaseSHA:     l.canonical.MainHeadSHA,
		ReplanOrderIDs: lost,
	})
	if err != nil {
		return err
	}
	if applied {
		l.logger.Info("re-planned lost rebases", "orders", lost)
	}
	return nil
}
