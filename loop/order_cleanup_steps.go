package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/simulator"
	"github.com/angelocarasig/polaris/worktree"
)

// orderWorktreeNames are the order's worktrees: its own and its agents',
// named in state or found on disk under its name.
func (l *Loop) orderWorktreeNames(order state.OrderNode) []string {
	orderWorktree := orderWorktreeName(order.OrderID)
	own := func(name string) bool { return name == orderWorktree || strings.HasPrefix(name, orderWorktree+"--") }
	names := map[string]bool{orderWorktree: true}
	for _, agent := range order.Agents {
		if own(agent.Worktree) {
			names[agent.Worktree] = true
		}
	}
	if entries, err := os.ReadDir(filepath.Dir(l.worktreePath(orderWorktree))); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && own(entry.Name()) {
				names[entry.Name()] = true
			}
		}
	}
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// cleanUpOrderWorktrees removes every worktree of the order, keeping their
// branches. A worktree with uncommitted changes is kept while the order's
// work was never pushed: those changes may be its only copy. It returns
// the worktrees kept.
func (l *Loop) cleanUpOrderWorktrees(order state.OrderNode, published bool, report *orderCleanupReport) map[string]bool {
	kept := map[string]bool{}
	for _, name := range l.orderWorktreeNames(order) {
		path := l.worktreePath(name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		what := "worktree " + name
		if !published {
			dirty, err := l.deps.Worktree.Status(name)
			if err != nil {
				kept[name] = true
				report.failed(l, what, fmt.Errorf("read uncommitted changes: %w", err))
				continue
			}
			if len(dirty) > 0 {
				kept[name] = true
				report.kept(l, what, "uncommitted changes ("+strings.Join(dirty, ", ")+") and no PR holds the work")
				continue
			}
		}
		if err := l.deps.Worktree.Cleanup(name, worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
			kept[name] = true
			report.failed(l, what, err)
			continue
		}
		if _, err := os.Stat(path); err == nil {
			kept[name] = true
			report.failed(l, what, errors.New("still on disk after its removal"))
			continue
		}
		l.forgetKeptWorktree(name)
		report.removed(l, what)
	}
	return kept
}

// cleanUpOrderBranches deletes the order's local branches. Once its PR
// merged or closed, every one goes. An order whose PR was never raised
// keeps its branch, the only copy of its work, and loses only the
// sub-branches whose commits are all, by patch, on it or on the
// integration branch. A branch checked out in a kept worktree stays.
func (l *Loop) cleanUpOrderBranches(order state.OrderNode, published bool, keptWorktrees map[string]bool, report *orderCleanupReport) {
	if order.Delivery == nil || strings.TrimSpace(order.Delivery.Branch) == "" {
		return
	}
	orderBranch := order.Delivery.Branch
	orderWorktree := orderWorktreeName(order.OrderID)
	for _, agent := range order.Agents {
		branch := agent.Branch
		if !strings.HasPrefix(branch, orderBranch+"--") || !l.deps.Worktree.BranchExists(branch) {
			continue
		}
		what := "branch " + branch
		if keptWorktrees[agent.Worktree] {
			report.kept(l, what, "its worktree is kept")
			continue
		}
		if !published {
			landed, err := l.deps.Worktree.PatchesLanded(branch, orderBranch)
			if err != nil {
				report.failed(l, what, err)
				continue
			}
			if !landed {
				report.kept(l, what, "it has commits on neither the order branch nor the integration branch")
				continue
			}
		}
		if err := l.deps.Worktree.DeleteBranch(branch); err != nil {
			report.failed(l, what, err)
			continue
		}
		report.removed(l, what)
	}
	if !l.deps.Worktree.BranchExists(orderBranch) {
		return
	}
	what := "branch " + orderBranch
	switch {
	case !published:
		report.kept(l, what, "no PR was raised, so it is the only copy of the order's work")
	case keptWorktrees[orderWorktree]:
		report.kept(l, what, "its worktree is kept")
	default:
		if err := l.deps.Worktree.DeleteBranch(orderBranch); err != nil {
			report.failed(l, what, err)
			return
		}
		report.removed(l, what)
	}
}

// cleanUpOrderSimulators deletes every clone made for the order: the ones
// the loop still meant to delete, the ones listed under the order's clone
// names, and the ones its loop record says were cloned. Delete also removes
// a clone's data folder simctl left behind. Only simulators named as this
// project's clones of the order are touched, and none a lease holds.
func (l *Loop) cleanUpOrderSimulators(ctx context.Context, job orderCleanupJob, report *orderCleanupReport) {
	if l.deps.Simulators == nil {
		return
	}
	targets := map[string]string{}
	for _, clone := range job.clones {
		targets[clone.UDID] = clone.Name
	}
	recorded := l.recordedClones(job.orderID, job.cloneNames)
	if !job.sims && len(recorded) == 0 {
		return
	}
	devices, err := l.deps.Simulators.List(ctx)
	if err != nil {
		report.failed(l, "simulators", fmt.Errorf("list simulators: %w", err))
		return
	}
	listed := map[string]string{}
	for _, device := range devices {
		listed[device.UDID] = device.Name
		if job.cloneNames[device.Name] {
			targets[device.UDID] = device.Name
		}
	}
	for udid, name := range recorded {
		if _, ok := targets[udid]; !ok {
			targets[udid] = name
		}
	}
	udids := make([]string, 0, len(targets))
	for udid := range targets {
		udids = append(udids, udid)
	}
	sort.Strings(udids)
	for _, udid := range udids {
		name := targets[udid]
		// A simulator renamed since is no longer the order's clone.
		if current, ok := listed[udid]; (ok && !job.cloneNames[current]) || job.inUse[udid] || udid == "" {
			continue
		}
		what := fmt.Sprintf("simulator %s (%s)", name, udid)
		err := l.deps.Simulators.Delete(ctx, udid)
		switch {
		case errors.Is(err, simulator.ErrNoDevice):
		case err != nil:
			report.failed(l, what, err)
		default:
			report.removed(l, what)
		}
	}
}

// recordedClones are the clones of the order its loop record names, by
// UDID, among names.
func (l *Loop) recordedClones(orderID string, names map[string]bool) map[string]string {
	clones := map[string]string{}
	data, err := os.ReadFile(agentwatch.LoopRecordPath(l.runtimeDir, orderID))
	if err != nil {
		return clones
	}
	for _, line := range strings.Split(string(data), "\n") {
		var rec agentwatch.LoopRecord
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Kind != agentwatch.LoopRecordSimCloned {
			continue
		}
		if name, udid := rec.Attrs["name"], rec.Attrs["udid"]; names[name] && udid != "" {
			clones[udid] = name
		}
	}
	return clones
}
