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
// agent (stop it first), work already merged into the order branch, one
// whose stopped session is still leaving its worktree, and a worktree with
// uncommitted changes unless cmd.Force. An agent on the order branch has
// nothing of its own to remove: it is only marked discarded.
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
		return l.discardOrderBranchAgent(order, agent, cmd.Reject)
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

// discardOrderBranchAgent gives up an agent that worked on the order
// branch: it is marked discarded, so the driver can tell it is not coming
// back, and nothing is removed, since its worktree and branch are the
// order's own. Whatever it committed stays on the order branch. A done
// agent needs reject, as on a sub-branch.
func (l *Loop) discardOrderBranchAgent(order state.OrderNode, agent state.AgentNode, reject bool) (any, error) {
	result := map[string]string{"agent_id": agent.ID, "branch": agent.Branch, "removed": "nothing: the agent worked on the order branch"}
	if agent.Discarded {
		return result, nil
	}
	if agent.Status == state.AgentDone && !reject {
		return nil, fmt.Errorf("agent %s is done; discard it with polaris agent discard %s --reject to give up its report", agent.ID, agent.ID)
	}
	if err := l.emitOrderEvent(ingest.EventAgentDiscarded, reducer.AgentEventPayload{OrderID: order.OrderID, AgentID: agent.ID}); err != nil {
		return nil, err
	}
	line := fmt.Sprintf("- %s polaris: discarded %s (%s, %s): it worked on the order branch, so nothing was removed; its commits stay there.\n",
		l.deps.Now().UTC().Format(time.RFC3339), agent.ID, agent.Role, agent.Status)
	if err := appendFile(agentwatch.LogPath(l.runtimeDir, order.OrderID), line); err != nil {
		l.logger.Warn("append to order log failed", "order", order.OrderID, "error", err)
	}
	return result, l.writeProjectionState()
}
