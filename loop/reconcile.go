package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func (l *Loop) reconcile(ctx context.Context) error {
	if !l.canonicalLoaded {
		if err := l.loadOrBootstrapCanonical(); err != nil {
			return l.classifySystemHard(
				"reconcile.load_canonical",
				"reconcile load canonical state failed",
				err,
			)
		}
	}
	if err := l.loadPendingReview(); err != nil {
		return l.classifySystemHard(
			"reconcile.load_pending_review",
			"reconcile load pending review failed",
			err,
		)
	}
	if err := l.reconcilePendingReview(); err != nil {
		return l.classifySystemHard(
			"reconcile.pending_review_prune",
			"reconcile pending review prune failed",
			err,
		)
	}
	if err := os.MkdirAll(filepath.Join(l.runtimeDir, "sessions"), 0o755); err != nil {
		return l.classifySystemHard(
			"reconcile.sessions_dir",
			"reconcile create sessions directory failed",
			err,
		)
	}

	if err := l.recoverAdoptedSessions(ctx); err != nil {
		return err
	}

	if err := l.ensureScheduleOrderPresent(); err != nil {
		return l.classifySystemHard(
			"reconcile.ensure_schedule",
			"reconcile ensure schedule order failed",
			err,
		)
	}
	if err := l.reconcileStaleDispatchStages(); err != nil {
		return l.classifySystemHard(
			"reconcile.stale_dispatch",
			"reconcile stale dispatch stages failed",
			err,
		)
	}
	if err := l.reconcileFailedOrders(); err != nil {
		return l.classifySystemHard(
			"reconcile.failed_orders",
			"reconcile failed orders archive failed",
			err,
		)
	}

	if len(l.cooks.adoptedSessions) > 0 {
		tickets := monitor.NewEventTicketMaterializer(l.runtimeDir)
		_ = tickets.Materialize(ctx, l.cooks.adoptedSessions)
	}

	// Recover stages stuck in "merging" status from a previous crash.
	// Must run after adopted session index is built.
	if err := l.reconcileMergingStages(); err != nil {
		return l.classifySystemHard(
			"reconcile.merging",
			"reconcile merging stages failed",
			err,
		)
	}

	return nil
}

// recoverAdoptedSessions recovers live sessions from all registered runtimes
// and builds the adopted targets/sessions index.
func (l *Loop) recoverAdoptedSessions(ctx context.Context) error {
	l.cooks.adoptedTargets = map[string]string{}
	l.cooks.adoptedSessions = l.cooks.adoptedSessions[:0]

	orders := projection.LegacyOrdersFile(l.canonical)
	orderMap := make(map[string]Order, len(orders.Orders))
	for _, o := range orders.Orders {
		orderMap[o.ID] = o
	}

	for _, rt := range l.deps.Runtimes {
		recovered, err := rt.Recover(ctx)
		if err != nil {
			l.classifyDegrade(
				"reconcile.runtime_recover",
				"runtime recovery degraded",
				err,
			)
			l.logger.Warn("runtime recovery failed", "err", err)
			continue
		}
		for _, rs := range recovered {
			if rs.OrderID != "" {
				l.cooks.adoptedTargets[rs.OrderID] = rs.SessionHandle.ID()
				stageIndex := 0
				var activeStage *Stage
				if order, ok := orderMap[rs.OrderID]; ok {
					if idx, s := activeStageForOrder(order); idx >= 0 {
						stageIndex = idx
						activeStage = s
					}
				}
				l.emitEvent(ingest.EventSessionAdopted, map[string]any{
					"order_id":    rs.OrderID,
					"stage_index": stageIndex,
					"attempt_id":  "adopted-" + rs.SessionHandle.ID(),
					"session_id":  rs.SessionHandle.ID(),
				})
				l.trackAdoptedInSummary(activeStage)
			}
			l.cooks.adoptedSessions = append(l.cooks.adoptedSessions, rs.SessionHandle.ID())
		}
	}
	return nil
}

// staleDispatchReason is recorded on an attempt that startup reconciliation
// found dispatching or running with no live session.
const staleDispatchReason = "restart cleared stale dispatch"

// ensureScheduleOrderPresent creates a schedule order when canonical state
// has no live schedule or schedule-bootstrap order. Without a schedule task
// type but with oops available, it creates the bootstrap order and moves it
// to the front of the queue.
func (l *Loop) ensureScheduleOrderPresent() error {
	if hasLiveCanonicalOrder(l.canonical, scheduleOrderID) || hasLiveCanonicalOrder(l.canonical, scheduleBootstrapOrderID) {
		return nil
	}
	order := scheduleOrder(l.config, "")
	bootstrap := !l.hasTaskType(scheduleOrderID) && l.hasTaskType("oops")
	if bootstrap {
		order = scheduleBootstrapOopsOrder(l.config)
	}
	created, err := l.emitOrderEventApplied(ingest.EventOrderCreated, orderCreatedPayload(order, l.registry))
	if err != nil {
		return err
	}
	if !created {
		return nil
	}
	if !bootstrap {
		l.logger.Info("startup injected schedule order")
		return l.writeProjectionState()
	}
	if err := l.emitOrderEvent(ingest.EventOrdersReordered, reducer.OrdersReorderedPayload{
		OrderIDs: []string{scheduleBootstrapOrderID},
	}); err != nil {
		return err
	}
	l.logger.Info("startup injected schedule bootstrap order")
	return l.writeProjectionState()
}

// hasLiveCanonicalOrder reports whether s holds a non-terminal order with
// the given ID, compared case-insensitively.
func hasLiveCanonicalOrder(s state.State, orderID string) bool {
	for id, order := range s.Orders {
		if strings.EqualFold(strings.TrimSpace(id), orderID) && !order.Status.IsTerminal() {
			return true
		}
	}
	return false
}

// canonicalOrdersBySequence returns the canonical orders in queue order:
// by sequence, then by ID.
func canonicalOrdersBySequence(s state.State) []state.OrderNode {
	orders := make([]state.OrderNode, 0, len(s.Orders))
	for _, order := range s.Orders {
		orders = append(orders, order)
	}
	slices.SortFunc(orders, func(a, b state.OrderNode) int {
		if a.Sequence != b.Sequence {
			return a.Sequence - b.Sequence
		}
		return strings.Compare(a.OrderID, b.OrderID)
	})
	return orders
}

// reconcileStaleDispatchStages emits stage_reset for every stage a previous
// process left dispatching or running, unless a live session was adopted for
// its order. Stages in review or merging are left for their own recovery.
func (l *Loop) reconcileStaleDispatchStages() error {
	changed := false
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		if order.Status.IsTerminal() {
			continue
		}
		if _, adopted := l.cooks.adoptedTargets[order.OrderID]; adopted {
			continue
		}
		for i, stage := range order.Stages {
			if stage.Status != state.StageDispatching && stage.Status != state.StageRunning {
				continue
			}
			if err := l.emitOrderEvent(ingest.EventStageReset, reducer.StageResetPayload{
				OrderID:    order.OrderID,
				StageIndex: i,
				Reason:     staleDispatchReason,
			}); err != nil {
				return err
			}
			changed = true
			if strings.EqualFold(strings.TrimSpace(order.OrderID), scheduleOrderID) {
				l.logger.Info("startup reset stale canonical schedule stage", "order", order.OrderID, "stage", i)
			} else {
				l.logger.Info("startup reset stale canonical dispatch stage", "order", order.OrderID, "stage", i)
			}
		}
	}
	if !changed {
		return nil
	}
	return l.writeProjectionState()
}

// reconcileFailedOrders archives failed orders with order_archived and stores
// summaries so the scheduler can decide whether to re-queue the work. The
// schedule order is kept, and so are delivery orders: they keep their
// branch, PR and tracker link, and resume on the same branch through requeue.
func (l *Loop) reconcileFailedOrders() error {
	var failures []reconciledFailure
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		if order.Status != state.OrderFailed || order.Delivery != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(order.OrderID), scheduleOrderID) {
			continue
		}
		failures = append(failures, failureSummary(order))
	}

	if len(failures) == 0 {
		return nil
	}

	for _, f := range failures {
		if err := l.emitOrderEvent(ingest.EventOrderArchived, reducer.OrderArchivedPayload{
			OrderID: f.OrderID,
		}); err != nil {
			return err
		}
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}

	l.reconciledFailures = failures
	for _, f := range failures {
		l.logger.Info("startup archived failed order",
			"order", f.OrderID, "title", f.Title, "task_key", f.TaskKey)
	}
	return nil
}

// failureSummary describes a failed order by its first failed stage.
func failureSummary(order state.OrderNode) reconciledFailure {
	f := reconciledFailure{
		OrderID: order.OrderID,
		Title:   order.Title,
	}
	for _, stage := range order.Stages {
		if stage.Status == state.StageFailed {
			f.TaskKey = stage.TaskKey
			f.Reason = extraString(stage.Extra, "failure_reason")
			break
		}
	}
	if f.Reason == "" && f.TaskKey != "" {
		f.Reason = "stage " + f.TaskKey + " failed"
	}
	return f
}

func timeNowUTC(nowFn func() time.Time) time.Time {
	if nowFn != nil {
		return nowFn().UTC()
	}
	return time.Now().UTC()
}

// reconciledFailure holds a summary of a failed order archived during startup.
type reconciledFailure struct {
	OrderID string
	Title   string
	TaskKey string
	Reason  string
}

// mergeRecoveryStage holds the canonical recovery data for a stage stuck in
// merging during a crash window.
type mergeRecoveryStage struct {
	orderID     string
	order       state.OrderNode
	stage       state.StageNode
	checkBranch string
}

// reconcileMergingStages recovers stages stuck in "merging" status after a
// crash. For each merging stage it reads the canonical merge recovery record and
// decides:
//   - metadata missing -> fail the stage
//   - live session adopted -> keep as "active"
//   - branch already merged (ancestor of HEAD) -> advance to completed
//   - branch exists but not merged -> re-enqueue MergeRequest
//   - branch gone + no live session -> fail the stage
func (l *Loop) reconcileMergingStages() error {
	merging, err := l.collectMergingStages()
	if err != nil {
		return err
	}
	for _, md := range merging {
		if err := l.reconcileOneMergingStage(md); err != nil {
			return err
		}
	}
	return nil
}

// collectMergingStages reads canonical state and returns recovery data for
// every stage in "merging" status.
func (l *Loop) collectMergingStages() ([]mergeRecoveryStage, error) {
	var result []mergeRecoveryStage
	for orderID, order := range l.canonical.Orders {
		if order.Status != state.OrderActive {
			continue
		}
		for _, stage := range order.Stages {
			if stage.Status != state.StageMerging {
				continue
			}
			checkBranch := ""
			if stage.Merge != nil {
				checkBranch = strings.TrimSpace(stage.Merge.WorktreeName)
				if strings.EqualFold(strings.TrimSpace(stage.Merge.Mode), "remote") && strings.TrimSpace(stage.Merge.Branch) != "" {
					checkBranch = strings.TrimSpace(stage.Merge.Branch)
				}
			}
			result = append(result, mergeRecoveryStage{
				orderID:     orderID,
				order:       order,
				stage:       stage,
				checkBranch: checkBranch,
			})
		}
	}
	return result, nil
}

// reconcileOneMergingStage applies the correct recovery action for a single
// merging stage based on its metadata and branch state.
func (l *Loop) reconcileOneMergingStage(md mergeRecoveryStage) error {
	if md.stage.Merge == nil || strings.TrimSpace(md.stage.Merge.WorktreeName) == "" {
		return l.failMissingMetadataStage(md)
	}
	if _, adopted := l.cooks.adoptedTargets[md.orderID]; adopted {
		return l.handleAlreadyAdoptedStage(md)
	}
	if isBranchMerged(l.projectDir, md.checkBranch) {
		return l.handleAlreadyMergedStage(md)
	}
	if branchExists(l.projectDir, md.checkBranch) {
		return l.requeueStaleMerge(md)
	}
	return l.failMissingBranchStage(md)
}

// failMissingMetadataStage fails a merging stage that has no merge metadata.
func (l *Loop) failMissingMetadataStage(md mergeRecoveryStage) error {
	l.logger.Warn("merging stage missing metadata, failing",
		"order", md.orderID, "stage", md.stage.StageIndex)
	return l.failMergingStage(md.orderID, md.stage.StageIndex,
		"merging stage missing merge metadata after crash")
}

// handleAlreadyAdoptedStage hands a merging stage back to the live session
// recovered for its order: session_adopted puts the stage back to running and
// drops the interrupted merge.
func (l *Loop) handleAlreadyAdoptedStage(md mergeRecoveryStage) error {
	l.logger.Info("merging stage has live session, resetting to active",
		"order", md.orderID, "stage", md.stage.StageIndex)
	sessionID := l.cooks.adoptedTargets[md.orderID]
	if err := l.emitEventChecked(ingest.EventSessionAdopted, map[string]any{
		"order_id":    md.orderID,
		"stage_index": md.stage.StageIndex,
		"attempt_id":  "adopted-" + sessionID,
		"session_id":  sessionID,
	}); err != nil {
		return err
	}
	return l.mirrorLegacyOrderFromCanonical(md.orderID)
}

// handleAlreadyMergedStage advances a merging stage whose branch is already
// an ancestor of HEAD (merge completed before crash).
func (l *Loop) handleAlreadyMergedStage(md mergeRecoveryStage) error {
	l.logger.Info("merging stage branch already merged, advancing",
		"order", md.orderID, "stage", md.stage.StageIndex, "branch", md.checkBranch)
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    md.orderID,
			stageIndex: md.stage.StageIndex,
			stage: Stage{
				TaskKey: md.stage.TaskKey,
				Skill:   md.stage.Skill,
				Runtime: md.stage.Runtime,
			},
		},
		worktreeName: md.stage.Merge.WorktreeName,
		worktreePath: l.worktreePath(md.stage.Merge.WorktreeName),
	}
	if err := l.emitEventChecked(ingest.EventMergeCompleted, map[string]any{
		"order_id":    md.orderID,
		"stage_index": md.stage.StageIndex,
	}); err != nil {
		return err
	}
	return l.advanceAndPersist(context.Background(), cook)
}

// requeueStaleMerge re-enqueues a merge for a stage whose branch still exists
// but was not merged before the crash.
func (l *Loop) requeueStaleMerge(md mergeRecoveryStage) error {
	l.logger.Info("merging stage branch exists, re-enqueueing merge",
		"order", md.orderID, "stage", md.stage.StageIndex, "branch", md.checkBranch)
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    md.orderID,
			stageIndex: md.stage.StageIndex,
			stage: Stage{
				TaskKey: md.stage.TaskKey,
				Skill:   md.stage.Skill,
				Runtime: md.stage.Runtime,
			},
		},
		worktreeName: md.stage.Merge.WorktreeName,
		worktreePath: l.worktreePath(md.stage.Merge.WorktreeName),
		session:      &adoptedSession{id: "crash-recovery", status: "completed"},
	}
	if l.mergeQueue != nil {
		l.mergeQueue.Enqueue(MergeRequest{Cook: cook})
		return nil
	}
	if err := l.mergeCookWorktree(context.Background(), cook); err != nil {
		if conflictErr := l.handleMergeConflict(cook, err); conflictErr != nil {
			return conflictErr
		}
		return nil
	}
	if err := l.emitEventChecked(ingest.EventMergeCompleted, map[string]any{
		"order_id":    md.orderID,
		"stage_index": md.stage.StageIndex,
	}); err != nil {
		return err
	}
	return l.advanceAndPersist(context.Background(), cook)
}

// failMissingBranchStage fails a merging stage whose branch no longer exists
// and has no live session.
func (l *Loop) failMissingBranchStage(md mergeRecoveryStage) error {
	l.logger.Warn("merging stage branch not found, failing",
		"order", md.orderID, "stage", md.stage.StageIndex, "branch", md.checkBranch)
	return l.failMergingStage(md.orderID, md.stage.StageIndex,
		"merge branch "+md.checkBranch+" not found after crash")
}

// failMergingStage transitions a stuck merging stage to failed through the
// canonical reducer and mirrors the legacy projection afterward.
func (l *Loop) failMergingStage(orderID string, stageIdx int, reason string) error {
	order, ok := l.canonical.Orders[orderID]
	if !ok {
		return fmt.Errorf("canonical order %q missing for merging-stage failure", orderID)
	}
	if stageIdx < 0 || stageIdx >= len(order.Stages) {
		return fmt.Errorf("canonical stage %d missing for order %q", stageIdx, orderID)
	}
	stage := order.Stages[stageIdx]
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    orderID,
			stageIndex: stageIdx,
			stage: Stage{
				TaskKey: stage.TaskKey,
				Skill:   stage.Skill,
				Runtime: stage.Runtime,
			},
		},
		worktreeName: latestStageMergeWorktree(stage),
	}
	if err := l.emitEventChecked(ingest.EventStageFailed, map[string]any{
		"order_id":      orderID,
		"stage_index":   stageIdx,
		"attempt_id":    latestAttemptID(stage),
		"session_id":    latestSessionID(stage),
		"worktree_name": latestStageWorktree(stage),
		"error":         reason,
	}); err != nil {
		return err
	}
	if err := l.mirrorLegacyOrderFromCanonical(orderID); err != nil {
		return err
	}
	l.recordStageFailure(cook, reason, OrderFailureClassStageTerminal, nil)
	l.classifyOrderHard(
		"reconcile.merging_stage_terminal",
		OrderFailureClassStageTerminal,
		orderID,
		stageIdx,
		reason,
		nil,
	)
	return nil
}

// extraString reads a string value from a stage's Extra map.
func extraString(extra map[string]json.RawMessage, key string) string {
	if extra == nil {
		return ""
	}
	raw, ok := extra[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

func latestAttemptID(stage state.StageNode) string {
	for i := len(stage.Attempts) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(stage.Attempts[i].AttemptID); id != "" {
			return id
		}
	}
	return ""
}

func latestSessionID(stage state.StageNode) string {
	for i := len(stage.Attempts) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(stage.Attempts[i].SessionID); id != "" {
			return id
		}
	}
	return ""
}

func latestStageWorktree(stage state.StageNode) string {
	if stage.Merge != nil && strings.TrimSpace(stage.Merge.WorktreeName) != "" {
		return strings.TrimSpace(stage.Merge.WorktreeName)
	}
	for i := len(stage.Attempts) - 1; i >= 0; i-- {
		if name := strings.TrimSpace(stage.Attempts[i].WorktreeName); name != "" {
			return name
		}
	}
	return ""
}

func latestStageMergeWorktree(stage state.StageNode) string {
	if stage.Merge == nil {
		return latestStageWorktree(stage)
	}
	return strings.TrimSpace(stage.Merge.WorktreeName)
}

// isBranchMerged checks if a branch is an ancestor of HEAD (already merged).
func isBranchMerged(projectDir string, branch string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return false
	}
	cmd := exec.Command("git", "-C", projectDir, "merge-base", "--is-ancestor", branch, "HEAD")
	return cmd.Run() == nil
}

// branchExists checks if a local or remote branch ref exists.
func branchExists(projectDir string, branch string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return false
	}
	cmd := exec.Command("git", "-C", projectDir, "for-each-ref", "--format=%(refname)",
		"refs/heads/"+branch,
		"refs/remotes/origin/"+branch,
		"refs/remotes/"+branch,
	)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func (l *Loop) refreshAdoptedTargets() {
	if len(l.cooks.adoptedTargets) == 0 {
		return
	}
	nextTargets := make(map[string]string, len(l.cooks.adoptedTargets))
	nextSessions := make([]string, 0, len(l.cooks.adoptedTargets))
	for target, sessionID := range l.cooks.adoptedTargets {
		metaPath := filepath.Join(l.runtimeDir, "sessions", sessionID, "meta.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(data, &meta); err != nil {
			continue
		}
		if stringx.Normalize(meta.Status) != "running" {
			continue
		}
		if !monitor.SessionPIDAlive(l.runtimeDir, sessionID) {
			continue
		}
		nextTargets[target] = sessionID
		nextSessions = append(nextSessions, sessionID)
	}
	l.cooks.adoptedTargets = nextTargets
	l.cooks.adoptedSessions = nextSessions
}

// adoptedSession is a minimal SessionHandle for crash-recovery merge scenarios
// where no live dispatcher session exists.
type adoptedSession struct {
	id     string
	status string
}

func (s *adoptedSession) ID() string     { return s.id }
func (s *adoptedSession) Status() string { return s.status }
func (s *adoptedSession) Outcome() loopruntime.SessionOutcome {
	return loopruntime.SessionOutcome{Status: loopruntime.SessionStatus(s.status)}
}
func (s *adoptedSession) TotalCost() float64  { return 0 }
func (s *adoptedSession) Terminate() error    { return nil }
func (s *adoptedSession) ForceKill() error    { return nil }
func (s *adoptedSession) VerdictPath() string { return "" }
func (s *adoptedSession) Controller() loopruntime.AgentController {
	return loopruntime.NoopController()
}

func (s *adoptedSession) Done() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}
