package loop

import (
	"fmt"
	"os"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/worktree"
)

// controlAgentDiscard gives up an agent's sub-branch work: it removes the
// agent's worktree and deletes its branch, logs it in the order's log.md,
// and marks the agent discarded, so order ready no longer counts its
// commits. A failed or stopped agent's work may go; a done agent's only
// with cmd.Reject, the driver rejecting finished work. It refuses a live
// agent (stop it first), work already merged into the order branch, an
// agent on the order branch, one whose stopped session is still leaving
// its worktree, and a worktree with uncommitted changes unless cmd.Force.
func (l *Loop) controlAgentDiscard(cmd ControlCommand) (any, error) {
	order, err := l.liveOrderForAgents(cmd.OrderID)
	if err != nil {
		return nil, err
	}
	ref := state.AgentRef{OrderID: order.OrderID, AgentID: strings.TrimSpace(cmd.AgentID)}
	agent, ok := l.canonicalAgent(ref)
	if !ok {
		return nil, fmt.Errorf("agent %q not found in order %s", ref.AgentID, order.OrderID)
	}
	switch {
	case agent.Status.IsLive():
		return nil, fmt.Errorf("agent %s is %s; stop it first with polaris agent stop %s", agent.ID, agent.Status, agent.ID)
	case order.Delivery == nil || agent.Branch == "" || agent.Branch == order.Delivery.Branch:
		return nil, fmt.Errorf("agent %s works on the order branch and has no sub-branch to discard", agent.ID)
	case agent.Worktree == "":
		return nil, fmt.Errorf("agent %s never started, so it made no worktree or commits to discard", agent.ID)
	}
	result := map[string]string{"agent_id": agent.ID, "worktree": agent.Worktree, "branch": agent.Branch}
	if agent.Discarded {
		return result, nil
	}
	if own, merged := l.subBranchWork(orderWorktreeName(order.OrderID), agent.Worktree, agent); own && merged {
		return nil, fmt.Errorf("agent %s's work is already merged into the order branch; there is nothing to discard", agent.ID)
	}
	if agent.Status == state.AgentDone && !cmd.Reject {
		return nil, fmt.Errorf("agent %s is done; merge its work with polaris agent merge %s, or reject it with polaris agent discard %s --reject",
			agent.ID, agent.ID, agent.ID)
	}
	for _, retiring := range l.agents.retiring {
		if retiring.worktree == agent.Worktree {
			return nil, fmt.Errorf("agent %s's session is still stopping in %s; discard it once it has ended", agent.ID, agent.Worktree)
		}
	}
	if _, err := os.Stat(l.worktreePath(agent.Worktree)); err == nil {
		dirty, err := l.deps.Worktree.Status(agent.Worktree)
		if err != nil {
			return nil, fmt.Errorf("read %s's changes: %w", agent.Worktree, err)
		}
		if len(dirty) > 0 && !cmd.Force {
			return nil, fmt.Errorf("agent %s's worktree %s has uncommitted changes (%s); discard with --force to drop them",
				agent.ID, agent.Worktree, strings.Join(dirty, ", "))
		}
		if err := l.deps.Worktree.Cleanup(agent.Worktree, worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
			return nil, fmt.Errorf("remove worktree %s: %w", agent.Worktree, err)
		}
	}
	if err := l.deps.Worktree.DeleteBranch(agent.Branch); err != nil {
		return nil, fmt.Errorf("delete branch %s: %w", agent.Branch, err)
	}
	if err := l.emitOrderEvent(ingest.EventAgentDiscarded, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID}); err != nil {
		return nil, err
	}
	verb := "discarded"
	if agent.Status == state.AgentDone {
		verb = "rejected and discarded"
	}
	line := fmt.Sprintf("- %s polaris: %s %s (%s, %s): removed its worktree %s and its branch %s, unmerged.\n",
		l.deps.Now().UTC().Format(time.RFC3339), verb, agent.ID, agent.Role, agent.Status, agent.Worktree, agent.Branch)
	if err := appendFile(agentwatch.LogPath(l.runtimeDir, order.OrderID), line); err != nil {
		l.logger.Warn("append to order log failed", "order", order.OrderID, "error", err)
	}
	return result, l.writeProjectionState()
}
