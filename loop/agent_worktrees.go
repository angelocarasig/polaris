package loop

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/worktree"
)

// removeFinishedAgentWorktrees removes the sub-branch worktrees of agents
// that have ended and run no session: once the agent's branch is merged
// into the order branch, deleting the merged branch too; or once the order
// has ended, keeping the branch, which may hold work nobody merged.
func (l *Loop) removeFinishedAgentWorktrees() {
	busy := map[string]bool{}
	for _, handle := range l.agents.handles {
		busy[handle.worktree] = true
	}
	for _, r := range l.agents.retiring {
		busy[r.worktree] = true
	}
	for orderID, order := range l.canonical.Orders {
		orderWorktree := orderWorktreeName(orderID)
		orderBranch := ""
		if order.Delivery != nil {
			orderBranch = order.Delivery.Branch
		}
		for _, agent := range order.Agents {
			name := orderWorktree + "--" + agent.ID
			if agent.Branch == "" || agent.Branch == orderBranch || agent.Status.IsLive() || busy[name] {
				continue
			}
			if _, err := os.Stat(l.worktreePath(name)); err != nil {
				l.forgetKeptWorktree(name)
				continue
			}
			// Uncommitted work is never thrown away: the worktree stays until
			// someone commits or removes it. While the order is active its
			// teacher or driver may reopen the agent to commit, so nothing is
			// said. Once the order has ended nobody will, so the log, the
			// order's log and the warnings say so, once for each set of
			// changes.
			if dirty, err := l.deps.Worktree.Status(name); err != nil || len(dirty) > 0 {
				if order.Status.IsTerminal() {
					l.logKeptWorktree(orderID, agent.ID, name, dirty, err)
					l.noteKeptWorktree(orderID, agent.ID, name, dirty)
				}
				continue
			}
			opts := worktree.CleanupOpts{KeepBranch: true}
			if !order.Status.IsTerminal() {
				if own, merged := l.subBranchWork(orderWorktree, name, agent); !own || !merged {
					continue
				}
				// Merged into the order branch, though not into main, which
				// Cleanup checks without Force.
				opts = worktree.CleanupOpts{Force: true}
			}
			if err := l.deps.Worktree.Cleanup(name, opts); err != nil {
				l.logger.Warn("remove agent worktree failed", "order", orderID, "agent", agent.ID, "worktree", name, "error", err)
				continue
			}
			l.forgetKeptWorktree(name)
			l.logger.Info("agent worktree removed", "order", orderID, "agent", agent.ID, "worktree", name, "branch_kept", opts.KeepBranch)
		}
	}
}

// uncommittedSubBranchWork refuses a finished report from an agent whose
// own sub-branch worktree has uncommitted changes: merging its branch
// would leave them behind, and nobody else commits there. An agent on the
// order branch shares it with the stage, which commits what is left.
func (l *Loop) uncommittedSubBranchWork(orderID string, agent state.AgentNode) error {
	order := l.canonical.Orders[orderID]
	if agent.Branch == "" || order.Delivery == nil || agent.Branch == order.Delivery.Branch || l.deps.Worktree == nil {
		return nil
	}
	name := orderWorktreeName(orderID) + "--" + agent.ID
	if _, err := os.Stat(l.worktreePath(name)); err != nil {
		return nil
	}
	dirty, err := l.deps.Worktree.Status(name)
	if err != nil {
		return fmt.Errorf("agent %s's report not taken: reading its worktree %s for uncommitted changes failed: %w", agent.ID, name, err)
	}
	if len(dirty) > 0 {
		return fmt.Errorf("agent %s's worktree %s has uncommitted changes (%s): commit them on your branch until `git status --porcelain` prints nothing, then report again; report with --blocked if you cannot go on",
			agent.ID, name, strings.Join(dirty, ", "))
	}
	return nil
}

// logKeptWorktree logs that an ended order keeps an agent's worktree for
// its uncommitted changes, once for each set of changes (or git error):
// the loop checks every cycle, and the state does not change between.
func (l *Loop) logKeptWorktree(orderID, agentID, name string, dirty []string, err error) {
	key := strings.Join(dirty, "\x00")
	if err != nil {
		key = "error: " + err.Error()
	}
	if logged, ok := l.agents.keptLogged[name]; ok && logged == key {
		return
	}
	l.agents.keptLogged[name] = key
	l.logger.Warn("agent worktree kept: it has uncommitted changes", "order", orderID, "agent", agentID, "worktree", name, "changes", dirty, "error", err)
}

// forgetKeptWorktree drops what was noted and logged about a worktree
// that is gone.
func (l *Loop) forgetKeptWorktree(name string) {
	delete(l.agents.keptDirty, name)
	delete(l.agents.keptLogged, name)
}

// noteKeptWorktree records, once, that an ended order keeps an agent's
// worktree because it has uncommitted changes: a line in the order's log,
// and a warning until the worktree is gone.
func (l *Loop) noteKeptWorktree(orderID, agentID, name string, dirty []string) {
	if _, noted := l.agents.keptDirty[name]; noted {
		return
	}
	path := l.worktreePath(name)
	l.agents.keptDirty[name] = fmt.Sprintf("order %s ended, but agent %s's worktree %s has uncommitted changes; commit or remove them, and Polaris removes the worktree", orderID, agentID, path)
	line := fmt.Sprintf("- %s polaris: kept agent %s's worktree %s: it has uncommitted changes (%s). Commit or remove them, and Polaris removes the worktree.\n",
		l.deps.Now().UTC().Format(time.RFC3339), agentID, path, strings.Join(dirty, ", "))
	if err := appendFile(agentwatch.LogPath(l.runtimeDir, orderID), line); err != nil {
		l.logger.Warn("append to order log failed", "order", orderID, "error", err)
	}
}

// keptWorktreeWarnings are the warnings about kept agent worktrees, sorted.
func (l *Loop) keptWorktreeWarnings() []string {
	warnings := make([]string, 0, len(l.agents.keptDirty))
	for _, w := range l.agents.keptDirty {
		warnings = append(warnings, w)
	}
	sort.Strings(warnings)
	return warnings
}

// appendFile adds text to the end of the file at path, creating it and its
// directory when missing.
func appendFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// subBranchWork reads an agent's sub-branch: whether it holds commits of
// its own, past the commit it started from, and whether the order branch
// holds them all. A head that cannot be read counts as no commits: a
// worktree that is gone was removed once its branch merged or was
// discarded. An order head or ancestry that cannot be read counts as not
// merged. A branch with no commits is not merged, though the order branch
// holds its start.
func (l *Loop) subBranchWork(orderWorktree, agentWorktree string, agent state.AgentNode) (own, merged bool) {
	head, err := l.deps.Worktree.Head(agentWorktree)
	if err != nil || agent.BaseSHA == "" || head == agent.BaseSHA {
		return false, false
	}
	orderHead, err := l.deps.Worktree.Head(orderWorktree)
	if err != nil {
		return true, false
	}
	merged, err = l.deps.Worktree.IsAncestor(orderWorktree, head, orderHead)
	return true, err == nil && merged
}
