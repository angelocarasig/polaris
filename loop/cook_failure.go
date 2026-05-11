package loop

import (
	"strings"

	"github.com/angelocarasig/polaris/worktree"
)

// recordStageFailure performs the state transition for a stage failure:
// builds failure metadata and emits StageFailed + OrderFailed loop events.
// It does NOT classify the order — callers handle classification after calling
// this (classifyOrderHard, classifyCookMistake, etc.).
func (l *Loop) recordStageFailure(cook *cookHandle, reason string, orderClass OrderFailureClass, mistake *AgentMistakeEnvelope) {
	failureMetadata := eventFailureMetadataForLoop(
		CycleFailureClassOrderHard,
		orderClass,
		mistake,
	)
	payload := StageFailedPayload{
		OrderID:    cook.orderID,
		StageIndex: cook.stageIndex,
		Reason:     reason,
		SessionID:  sessionIDPtr(cook),
		Failure:    &failureMetadata,
	}
	if mistake != nil {
		payload.AgentMistake = mistake
	}
	_ = l.events.Emit(LoopEventStageFailed, payload)
	_ = l.events.Emit(LoopEventOrderFailed, OrderFailedPayload{
		OrderID:      cook.orderID,
		Reason:       reason,
		AgentMistake: mistake,
		Failure:      &failureMetadata,
	})
}

// removeUnchangedOrderWorktree removes the worktree and the branch of a
// delivery order that completed without a commit or a PR: neither holds
// anything to keep. Every other cleanup keeps the order branch.
func (l *Loop) removeUnchangedOrderWorktree(cook *cookHandle) {
	name := strings.TrimSpace(cook.worktreeName)
	delivery := l.canonical.Orders[cook.orderID].Delivery
	if name == "" || delivery == nil || delivery.HeadSHA != delivery.BaseSHA || delivery.PRNumber != 0 {
		return
	}
	l.removeWorktreeAndBranch(cook.orderID, name, delivery.Branch)
}

// removeWorktreeAndBranch removes worktree name, then deletes exactly branch.
// Cleanup keeps the branch: it would guess the branch from the worktree name
// and could delete a user branch named like it.
func (l *Loop) removeWorktreeAndBranch(orderID, name, branch string) {
	if err := l.deps.Worktree.Cleanup(name, worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
		l.logger.Warn("remove order worktree failed", "order", orderID, "worktree", name, "error", err)
		return
	}
	if strings.TrimSpace(branch) == "" {
		return
	}
	if err := l.deps.Worktree.DeleteBranch(branch); err != nil {
		l.logger.Warn("delete order branch failed", "order", orderID, "branch", branch, "error", err)
	}
}

// cleanupCookWorktree removes the cook's worktree if it has a non-empty name.
// The order branch is kept: it holds the order's commits, and a failed order
// resumes on it when requeued.
func (l *Loop) cleanupCookWorktree(cook *cookHandle) {
	if strings.TrimSpace(cook.worktreeName) != "" {
		_ = l.deps.Worktree.Cleanup(cook.worktreeName, worktree.CleanupOpts{Force: true, KeepBranch: true})
	}
}
