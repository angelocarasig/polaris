package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/simulator"
)

// orderCleanupFile, in a done order's runtime directory, records the
// cleanup of the order's leftovers. Once it records a cleanup with no
// failure, made after the order last ran, the order is not cleaned again.
const orderCleanupFile = "cleanup.json"

// orderCleanupRetry is the wait before cleaning an order again after a
// step failed.
const orderCleanupRetry = 10 * time.Minute

// orderCleanupMaxRunning bounds the cleanups running at once: the startup
// sweep can find many done orders.
const orderCleanupMaxRunning = 2

// skillWorkDirs are the directories under the state directory where skills
// keep an order's working files, in <dir>/<order>: build products (derived),
// profiler raw data (profile), the pilot's and the test runner's work dirs.
// The proof they produce is copied into state/proof/<order>.
var skillWorkDirs = []string{"derived", "profile", "pilot", "test-proof"}

// orderCleanups tracks the cleanups of done orders. Only the loop's
// goroutine touches it, apart from results and wg.
type orderCleanups struct {
	// async runs each cleanup's slow steps (files, simulators, GitHub) off
	// the loop's goroutine; Run sets it. Otherwise a cleanup finishes
	// within the cycle that starts it.
	async   bool
	running map[string]bool
	// settled are the orders cleaned, or found cleaned, by this loop.
	settled map[string]bool
	// retryAt is when an order whose cleanup failed is tried again.
	retryAt map[string]time.Time
	results chan orderCleanupReport
	wg      sync.WaitGroup
}

// orderCleanupReport is what a cleanup removed, kept and failed to
// remove, as orderCleanupFile holds it.
type orderCleanupReport struct {
	OrderID   string    `json:"order_id"`
	Status    string    `json:"status"`
	CleanedAt time.Time `json:"cleaned_at"`
	Removed   []string  `json:"removed"`
	Kept      []string  `json:"kept"`
	Failed    []string  `json:"failed"`
}

// orderCleanupJob is what the slow steps of an order's cleanup need,
// copied from canonical state and the loop on its goroutine.
type orderCleanupJob struct {
	orderID string
	// merged is a completed order with a PR: its PR merged.
	merged   bool
	branch   string
	prNumber int
	// cloneNames are the names this project's clones for the order's
	// agents and stages have.
	cloneNames map[string]bool
	// clones are the order's clones the loop still meant to delete.
	clones []simulator.Device
	// inUse are the UDIDs that leases hold.
	inUse map[string]bool
	// sims is whether to look for the order's clones at all.
	sims bool
}

func (r *orderCleanupReport) removed(l *Loop, what string) {
	r.Removed = append(r.Removed, what)
	l.logger.Info("order cleanup removed", "order", r.OrderID, "what", what)
}

func (r *orderCleanupReport) kept(l *Loop, what, why string) {
	r.Kept = append(r.Kept, what+": "+why)
	l.logger.Info("order cleanup kept", "order", r.OrderID, "what", what, "reason", why)
}

func (r *orderCleanupReport) failed(l *Loop, what string, err error) {
	r.Failed = append(r.Failed, what+": "+err.Error())
	l.logger.Warn("order cleanup step failed", "order", r.OrderID, "what", what, "error", err)
}

// cleanUpDoneOrders removes the leftovers of every done order: completed
// (its PR merged, its issue done) or cancelled (closed). It runs at startup,
// for orders that ended while no loop ran, and each cycle. An order is
// cleaned once nothing of it runs any more, and once again only if a step
// failed or it ran again since. Orders that are not done are never
// touched.
func (l *Loop) cleanUpDoneOrders(ctx context.Context) {
	l.applyOrderCleanups()
	ids := make([]string, 0, len(l.canonical.Orders))
	for id := range l.canonical.Orders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := l.deps.Now()
	for _, id := range ids {
		if len(l.cleanups.running) >= orderCleanupMaxRunning {
			return
		}
		order := l.canonical.Orders[id]
		if !order.Status.IsDone() || isLoopControlOrder(id) || l.cleanups.running[id] || l.cleanups.settled[id] {
			continue
		}
		if at, ok := l.cleanups.retryAt[id]; ok && now.Before(at) {
			continue
		}
		if l.orderCleanedUp(order) {
			l.cleanups.settled[id] = true
			continue
		}
		if l.orderStillBusy(order) {
			continue
		}
		l.startOrderCleanup(ctx, order)
	}
}

// applyOrderCleanups takes the reports of finished cleanups.
func (l *Loop) applyOrderCleanups() {
	for {
		select {
		case report := <-l.cleanups.results:
			delete(l.cleanups.running, report.OrderID)
			if len(report.Failed) > 0 {
				l.cleanups.retryAt[report.OrderID] = l.deps.Now().Add(orderCleanupRetry)
				continue
			}
			delete(l.cleanups.retryAt, report.OrderID)
			l.cleanups.settled[report.OrderID] = true
		default:
			return
		}
	}
}

// waitForOrderCleanups waits up to timeout for running cleanups to end.
func (l *Loop) waitForOrderCleanups(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		l.cleanups.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// orderCleanedUp reports whether the order's cleanup record shows a
// cleanup with no failure, made after the order last ran.
func (l *Loop) orderCleanedUp(order state.OrderNode) bool {
	data, err := os.ReadFile(filepath.Join(agentwatch.OrderDir(l.runtimeDir, order.OrderID), orderCleanupFile))
	if err != nil {
		return false
	}
	var report orderCleanupReport
	if json.Unmarshal(data, &report) != nil || len(report.Failed) > 0 {
		return false
	}
	return !orderLastRan(order).After(report.CleanedAt)
}

// orderLastRan is when a session of the order last started: a requeued
// order runs again after its cleanup.
func orderLastRan(order state.OrderNode) time.Time {
	var last time.Time
	later := func(t time.Time) {
		if t.After(last) {
			last = t
		}
	}
	for _, stage := range order.Stages {
		for _, attempt := range stage.Attempts {
			later(attempt.StartedAt)
		}
	}
	for _, agent := range order.Agents {
		later(agent.StartedAt)
		for _, attempt := range agent.Attempts {
			later(attempt.StartedAt)
		}
	}
	return last
}

// orderStillBusy reports whether anything of the done order still runs:
// a stage session, its driver, an agent session, a lease, or the
// delivery effect that deletes its branch.
func (l *Loop) orderStillBusy(order state.OrderNode) bool {
	id := order.OrderID
	if l.cooks.activeCooksByOrder[id] != nil || l.cooks.reviewDrivers[id] != nil {
		return true
	}
	if _, ok := l.cooks.adoptedTargets[id]; ok {
		return true
	}
	for ref := range l.agents.handles {
		if ref.OrderID == id {
			return true
		}
	}
	for ref := range l.agents.resumeLater {
		if ref.OrderID == id {
			return true
		}
	}
	orderWorktree := orderWorktreeName(id)
	for _, r := range l.agents.retiring {
		if r.worktree == orderWorktree || strings.HasPrefix(r.worktree, orderWorktree+"--") {
			return true
		}
	}
	for _, agent := range order.Agents {
		if agent.Status.IsLive() {
			return true
		}
	}
	for _, lease := range l.canonical.Simulators.Leases {
		if lease.OrderID == id {
			return true
		}
	}
	for _, record := range l.effectLedger.All() {
		if record.Effect.Type == reducer.EffectDeleteBranch && effectOrderID(record.Effect) == id &&
			record.Status != reducer.EffectLedgerDone && record.Status != reducer.EffectLedgerFailed {
			return true
		}
	}
	return false
}

// startOrderCleanup removes the order's worktrees and branches, then its
// simulators, files and remote branch, off the loop's goroutine when the
// loop runs.
func (l *Loop) startOrderCleanup(ctx context.Context, order state.OrderNode) {
	report := orderCleanupReport{OrderID: order.OrderID, Status: string(order.Status)}
	published := order.Delivery != nil && order.Delivery.PRNumber > 0
	kept := l.cleanUpOrderWorktrees(order, published, &report)
	l.cleanUpOrderBranches(order, published, kept, &report)
	job := l.orderCleanupJob(order, published)
	l.cleanups.running[order.OrderID] = true
	l.cleanups.wg.Add(1)
	finish := func() {
		defer l.cleanups.wg.Done()
		l.cleanups.results <- l.finishOrderCleanup(ctx, job, report)
	}
	if !l.cleanups.async {
		finish()
		l.applyOrderCleanups()
		return
	}
	go finish()
}

// orderCleanupJob gathers, on the loop's goroutine, what the slow steps
// need. It takes over the order's clones the loop still meant to delete.
func (l *Loop) orderCleanupJob(order state.OrderNode, published bool) orderCleanupJob {
	job := orderCleanupJob{
		orderID:    order.OrderID,
		merged:     published && order.Status == state.OrderCompleted,
		cloneNames: map[string]bool{},
		inUse:      map[string]bool{},
	}
	if order.Delivery != nil {
		job.branch = strings.TrimSpace(order.Delivery.Branch)
		job.prNumber = order.Delivery.PRNumber
	}
	if l.deps.Simulators == nil {
		return job
	}
	project := l.simProject()
	for _, agent := range order.Agents {
		job.cloneNames[state.SimCloneName(project, order.OrderID, agent.ID)] = true
	}
	for _, stage := range order.Stages {
		if stage.TaskKey != "" {
			job.cloneNames[state.SimCloneName(project, order.OrderID, stage.TaskKey)] = true
		}
	}
	for _, lease := range l.canonical.Simulators.Leases {
		if lease.UDID != "" {
			job.inUse[lease.UDID] = true
		}
	}
	for leaseID, clone := range l.sims.clones {
		if !job.cloneNames[clone.Name] {
			continue
		}
		if lease, ok := l.simLease(leaseID); ok && lease.Status == state.SimHeld {
			continue
		}
		delete(l.sims.clones, leaseID)
		job.clones = append(job.clones, clone)
	}
	for udid, pending := range l.sims.pendingDeletes {
		if job.cloneNames[pending.clone.Name] {
			delete(l.sims.pendingDeletes, udid)
			job.clones = append(job.clones, pending.clone)
		}
	}
	job.sims = l.config.Proof.IOS != nil || len(job.clones) > 0
	return job
}

// finishOrderCleanup runs the slow steps, each on its own, so one failing
// does not stop the rest, then records what the cleanup did.
func (l *Loop) finishOrderCleanup(ctx context.Context, job orderCleanupJob, report orderCleanupReport) orderCleanupReport {
	l.cleanUpOrderSimulators(ctx, job, &report)
	l.cleanUpOrderFiles(job, &report)
	l.cleanUpRemoteBranch(ctx, job, &report)
	report.CleanedAt = l.deps.Now().UTC()
	l.recordOrderCleanup(report)
	return report
}

// buildOutputDir reports whether name is a directory a build writes:
// derived data, products, package checkouts, result bundles.
func buildOutputDir(name string) bool {
	switch name {
	case "DerivedData", "dd", "Build", ".build", "SourcePackages", "node_modules":
		return true
	}
	return strings.HasSuffix(name, ".xcresult") || strings.HasSuffix(name, ".xcarchive")
}

// cleanUpOrderFiles removes the order's working files: every agent's and
// stage's scratch (jobs and build output included), build output anywhere
// else in an agent's folder, the skills' work dirs (derived data, profiler
// raw data, pilot and test runs) and the proof's derived caches. The
// order's log, loop record, enforcement record, verify script, plan,
// agents' briefs, instructions and reports, the sessions and the proof
// stay.
func (l *Loop) cleanUpOrderFiles(job orderCleanupJob, report *orderCleanupReport) {
	if !orderRecordIDPattern.MatchString(job.orderID) {
		report.failed(l, "files", fmt.Errorf("order id %q is not a plain path segment", job.orderID))
		return
	}
	layout := paths.New(l.projectDir)
	remove := func(path string) {
		if _, err := os.Lstat(path); err != nil {
			return
		}
		what := "folder " + path
		if rel, err := filepath.Rel(l.runtimeDir, path); err == nil && !strings.HasPrefix(rel, "..") {
			what = "folder " + filepath.ToSlash(rel)
		}
		if err := os.RemoveAll(path); err != nil {
			report.failed(l, what, err)
			return
		}
		report.removed(l, what)
	}
	orderDir := agentwatch.OrderDir(l.runtimeDir, job.orderID)
	for _, sub := range []string{"agents", "stages"} {
		entries, err := os.ReadDir(filepath.Join(orderDir, sub))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(orderDir, sub, entry.Name())
			remove(filepath.Join(dir, "scratch"))
			var builds []string
			_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || !d.IsDir() || path == dir {
					return nil
				}
				if buildOutputDir(d.Name()) {
					builds = append(builds, path)
					return filepath.SkipDir
				}
				return nil
			})
			for _, path := range builds {
				remove(path)
			}
		}
	}
	for _, kind := range skillWorkDirs {
		remove(filepath.Join(layout.State, kind, job.orderID))
	}
	if dir, err := layout.ProofState(job.orderID); err == nil {
		remove(filepath.Join(dir, proofDerivedDir))
	}
}

// cleanUpRemoteBranch deletes the remote branch of an order whose PR
// merged, unless another open PR uses it. Deleting a branch GitHub already
// removed is not an error.
func (l *Loop) cleanUpRemoteBranch(ctx context.Context, job orderCleanupJob, report *orderCleanupReport) {
	if !job.merged || job.branch == "" || l.deps.GitHub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, githubEffectTimeout)
	defer cancel()
	what := "remote branch " + job.branch
	pr, found, err := l.deps.GitHub.PRForBranch(ctx, job.branch)
	if err != nil {
		report.failed(l, what, fmt.Errorf("find PRs of the branch: %w", err))
		return
	}
	if found && pr.State == github.PRStatusOpen && pr.Number != job.prNumber {
		report.kept(l, what, fmt.Sprintf("open PR #%d uses it", pr.Number))
		return
	}
	if err := l.deps.GitHub.DeleteRemoteBranch(ctx, job.branch); err != nil {
		report.failed(l, what, err)
		return
	}
	report.removed(l, what+" (deleted, or already gone)")
}

// recordOrderCleanup records the cleanup: a line in the order's log and a
// record in its loop.ndjson when it changed or kept anything, and, when no
// step failed, the cleanup file that ends it.
func (l *Loop) recordOrderCleanup(report orderCleanupReport) {
	id := report.OrderID
	summary := orderCleanupSummary(report)
	l.logger.Info("done order cleaned up", "order", id, "removed", len(report.Removed), "kept", len(report.Kept), "failed", len(report.Failed))
	if summary != "" {
		line := fmt.Sprintf("- %s polaris: cleaned up the done order: %s\n", report.CleanedAt.Format(time.RFC3339), summary)
		if err := appendFile(agentwatch.LogPath(l.runtimeDir, id), line); err != nil {
			l.logger.Warn("append to order log failed", "order", id, "error", err)
		}
		l.orderRecords.record(id, agentwatch.LoopRecord{
			At: report.CleanedAt, Kind: agentwatch.LoopRecordCleanedUp, Level: slog.LevelInfo.String(),
			Message: "cleaned up the done order: " + summary,
			Attrs: map[string]string{
				"removed": strings.Join(report.Removed, "; "),
				"kept":    strings.Join(report.Kept, "; "),
				"failed":  strings.Join(report.Failed, "; "),
			},
		})
	}
	if len(report.Failed) > 0 || !orderRecordIDPattern.MatchString(id) {
		return
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return
	}
	dir := agentwatch.OrderDir(l.runtimeDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		l.logger.Warn("record order cleanup failed", "order", id, "error", err)
		return
	}
	if err := filex.WriteFileAtomic(filepath.Join(dir, orderCleanupFile), append(data, '\n')); err != nil {
		l.logger.Warn("record order cleanup failed", "order", id, "error", err)
	}
}

// orderCleanupSummary is a one-line account of the cleanup; empty when it
// found nothing to remove or keep and nothing failed.
func orderCleanupSummary(report orderCleanupReport) string {
	var parts []string
	if len(report.Removed) > 0 {
		parts = append(parts, "removed "+strings.Join(report.Removed, ", "))
	}
	if len(report.Kept) > 0 {
		parts = append(parts, "kept "+strings.Join(report.Kept, ", "))
	}
	if len(report.Failed) > 0 {
		parts = append(parts, "failed to remove "+strings.Join(report.Failed, ", ")+"; trying again later")
	}
	return strings.Join(parts, "; ")
}
