package loop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/internal/commitmsg"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/worktree"
)

// stageCommitMessage is the message of the commit Polaris makes for what a
// stage left uncommitted: one line in the "<type>: <subject>" format,
// lowercase and at most commitmsg.MaxLen characters.
func stageCommitMessage(orderID, taskKey string) string {
	stage := strings.Join(strings.Fields(taskKey), " ")
	if stage == "" {
		stage = "work"
	}
	line := strings.ToLower(fmt.Sprintf("chore: %s stage for %s", stage, strings.TrimSpace(orderID)))
	return commitmsg.Truncate(line)
}

// sanitizeOrderBranch strips attribution from the delivery order's own
// commits in its worktree (see worktree.App.SanitizeMessages) and returns
// the branch head after it. Commits on the order's recorded base and on the
// remote-tracking delivery base are never touched.
//
// It runs when a stage's session has ended and before its stage_completed
// (or a failed land's stage_failed) records the head. No session works in
// the worktree then, and every push Polaris makes follows that record, so
// the head the reducer records, proves, leases and pushes is the rewritten
// one. Orders without a branch are left alone and head is returned as is,
// and so is a worktree with another branch checked out than
// refs/heads/<Delivery.Branch>: that is logged, and nothing is rewritten.
func (l *Loop) sanitizeOrderBranch(orderID, name, head string) (string, error) {
	order, ok := l.canonical.Orders[orderID]
	if !ok || order.Delivery == nil || strings.TrimSpace(order.Delivery.Branch) == "" || l.deps.Worktree == nil {
		return head, nil
	}
	base := strings.TrimSpace(order.Delivery.BaseSHA)
	if base == "" {
		return head, nil
	}
	exclude := []string{base}
	if remote, branch := strings.TrimSpace(l.config.GitHub.Remote), strings.TrimSpace(l.config.GitHub.Base); remote != "" && branch != "" {
		exclude = append(exclude, "refs/remotes/"+remote+"/"+branch)
	}
	orderBranch := strings.TrimSpace(order.Delivery.Branch)
	result, err := l.deps.Worktree.SanitizeMessages(name, orderBranch, exclude...)
	if errors.Is(err, worktree.ErrBranchMismatch) {
		// Never rewrite a branch that isn't the order's.
		l.logger.Warn("order worktree is not on the order branch; commit messages left as they are",
			"order", orderID, "worktree", name, "branch", orderBranch, "err", err)
		return head, nil
	}
	if err != nil {
		return "", fmt.Errorf("sanitize commit messages: %w", err)
	}
	if result.Rewritten > 0 {
		l.logger.Info("removed attribution from commit messages",
			"order", orderID, "worktree", name, "commits", result.Rewritten, "before", result.Before, "head", result.Head)
	}
	for _, flagged := range result.Flagged {
		if l.flaggedCommits[flagged.SHA] {
			continue
		}
		if l.flaggedCommits == nil {
			l.flaggedCommits = map[string]bool{}
		}
		l.flaggedCommits[flagged.SHA] = true
		l.logger.Warn("commit message mentions AI",
			"order", orderID, "sha", flagged.SHA, "subject", flagged.Subject, "mentions", flagged.Mentions)
		_ = l.events.Emit(LoopEventCommitAIMention, CommitAIMentionPayload{
			OrderID: orderID, SHA: flagged.SHA, Subject: flagged.Subject, Mentions: flagged.Mentions,
		})
	}
	if strings.TrimSpace(result.Head) == "" {
		return head, nil
	}
	return result.Head, nil
}

// isLandStage reports whether the cook runs its order's land stage.
func (l *Loop) isLandStage(cook *cookHandle) bool {
	_, stage, ok := l.canonical.LookupStage(cook.orderID, cook.stageIndex)
	return ok && stage.Kind == state.StageKindLand
}
