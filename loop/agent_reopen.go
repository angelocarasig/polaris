package loop

import (
	"fmt"
	"os"

	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/monitor"
)

// sessionStillStopping reports whether an agent's stopped session still
// runs: retiring under this loop, or left by an earlier one. Reopening the
// agent then would resume a conversation that is still going.
func (l *Loop) sessionStillStopping(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if r, ok := l.agents.retiring[sessionID]; ok {
		select {
		case <-r.session.Done():
		default:
			return true
		}
	}
	if _, ok := l.agents.orphans[sessionID]; ok {
		return monitor.SessionAlive(l.runtimeDir, sessionID)
	}
	return false
}

// withMergedWorkNote puts mergedWorkNote before prompt when it applies.
func (l *Loop) withMergedWorkNote(order state.OrderNode, agent state.AgentNode, prompt string) string {
	if note := l.mergedWorkNote(order, agent); note != "" {
		return note + "\n\n" + prompt
	}
	return prompt
}

// mergedWorkNote tells a sub-branch agent, such as a student steered or
// reopened for a fix round, that its earlier work is already merged into
// the order branch, naming the order branch's head: after the merge its
// own branch's history no longer shows its commits where it left them,
// and an agent not told so goes looking for them. It is empty for an
// agent on the order branch, or one whose work is not merged.
//
// An ended agent's sub-branch worktree that is gone while the order is
// still open was removed because its branch was merged
// (removeFinishedAgentWorktrees), so that counts as merged too.
func (l *Loop) mergedWorkNote(order state.OrderNode, agent state.AgentNode) string {
	if l.deps.Worktree == nil || order.Delivery == nil || agent.Branch == "" || agent.Branch == order.Delivery.Branch || agent.Worktree == "" {
		return ""
	}
	orderWorktree := orderWorktreeName(order.OrderID)
	merged := false
	if _, err := os.Stat(l.worktreePath(agent.Worktree)); err != nil {
		merged = os.IsNotExist(err) && !agent.Status.IsLive()
	} else {
		own, ancestor := l.subBranchWork(orderWorktree, agent.Worktree, agent)
		merged = own && ancestor
	}
	if !merged {
		return ""
	}
	head, err := l.deps.Worktree.Head(orderWorktree)
	if err != nil || head == "" {
		return ""
	}
	return fmt.Sprintf("Your earlier work is merged into the order branch at %s; start from there.", shortSHA(head))
}

// shortSHA is the first 8 characters of a commit SHA.
func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
