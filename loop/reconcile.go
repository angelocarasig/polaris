package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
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
	if err := os.MkdirAll(filepath.Join(l.runtimeDir, "sessions"), 0o755); err != nil {
		return l.classifySystemHard(
			"reconcile.sessions_dir",
			"reconcile create sessions directory failed",
			err,
		)
	}

	l.reattachSessions(ctx)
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
	if err := l.failAgentsLeftByARestart(); err != nil {
		return l.classifySystemHard(
			"reconcile.agents",
			"reconcile agents left by a restart failed",
			err,
		)
	}
	// After the agents: their failure reclaims their leases, so their
	// clones are swept too.
	l.sweepSimulators(ctx)
	// Orders that went done while no loop ran, or before cleanup existed.
	l.cleanUpDoneOrders(ctx)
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

	return nil
}

// recoverAdoptedSessions recovers live sessions from all registered runtimes
// and builds the adopted targets/sessions index.
func (l *Loop) recoverAdoptedSessions(ctx context.Context) error {
	l.cooks.adoptedTargets = map[string]string{}
	l.cooks.adoptedSessions = l.cooks.adoptedSessions[:0]

	orders := legacyOrdersView(l.canonical)
	orderMap := make(map[string]Order, len(orders.Orders))
	for _, o := range orders.Orders {
		orderMap[o.ID] = o
	}
	reattached := map[string]bool{}
	for _, id := range l.liveSessionIDs() {
		reattached[id] = true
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
			if reattached[rs.SessionHandle.ID()] {
				continue
			}
			if _, active := l.cooks.activeCooksByOrder[rs.OrderID]; active {
				continue
			}
			if rs.OrderID != "" {
				l.trackAdoptedInSummary(l.adoptSession(orderMap, rs.OrderID, rs.SessionHandle.ID()))
			}
			l.cooks.adoptedSessions = append(l.cooks.adoptedSessions, rs.SessionHandle.ID())
		}
	}
	return nil
}

// adoptSession makes a recovered session its order's cook and records it
// as an attempt of the order's active stage, so the stage links the
// session that runs it. It returns that stage, nil when the order has none.
func (l *Loop) adoptSession(orderMap map[string]Order, orderID, sessionID string) *Stage {
	l.cooks.adoptedTargets[orderID] = sessionID
	stageIndex := 0
	var activeStage *Stage
	if order, ok := orderMap[orderID]; ok {
		if idx, s := activeStageForOrder(order); idx >= 0 {
			stageIndex = idx
			activeStage = s
		}
	}
	l.emitEvent(ingest.EventSessionAdopted, map[string]any{
		"order_id":    orderID,
		"stage_index": stageIndex,
		"attempt_id":  "adopted-" + sessionID,
		"session_id":  sessionID,
	})
	return activeStage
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

// orphanedStageReason is recorded on an attempt that a cycle found
// dispatching or running with no cook dispatched for its stage.
const orphanedStageReason = "stage running with no session"

// reconcileStaleDispatchStages resets, at startup, every stage a previous
// process left dispatching or running with no live session adopted for its
// order.
func (l *Loop) reconcileStaleDispatchStages() error {
	reset, err := l.resetStagesWithoutSession(staleDispatchReason)
	if err != nil || !reset {
		return err
	}
	return l.writeProjectionState()
}

// reconcileOrphanedStages resets, each cycle, every stage left dispatching or
// running with no cook dispatched for it, so no stage holds its order and a
// concurrency slot forever. Dispatch records a cook in the same step that
// marks its stage busy, so a busy stage without one is never coming back.
func (l *Loop) reconcileOrphanedStages() error {
	reset, err := l.resetStagesWithoutSession(orphanedStageReason)
	if err != nil || !reset {
		return err
	}
	return l.writeProjectionState()
}

// resetStagesWithoutSession emits stage_reset for every dispatching or
// running stage of a live order that has no session: no cook dispatched for
// that stage index and no session adopted for the order. Stages in review are
// left for their own recovery. It reports whether it reset any stage.
func (l *Loop) resetStagesWithoutSession(reason string) (bool, error) {
	changed := false
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		if order.Status.IsTerminal() {
			continue
		}
		if _, adopted := l.cooks.adoptedTargets[order.OrderID]; adopted {
			continue
		}
		cook := l.cooks.activeCooksByOrder[order.OrderID]
		for i, stage := range order.Stages {
			if stage.Status != state.StageDispatching && stage.Status != state.StageRunning {
				continue
			}
			if cook != nil && cook.stageIndex == i {
				continue
			}
			if err := l.emitOrderEvent(ingest.EventStageReset, reducer.StageResetPayload{
				OrderID:    order.OrderID,
				StageIndex: i,
				Reason:     reason,
			}); err != nil {
				return changed, err
			}
			changed = true
			l.logger.Warn("reset stage with no session", "order", order.OrderID, "stage", i, "task_key", stage.TaskKey, "reason", reason)
		}
	}
	return changed, nil
}

// reconcileFailedOrders archives failed orders with order_archived and stores
// summaries so the scheduler can decide whether to re-queue the work. The
// schedule order is kept, and so are orders with delivery work (a branch or
// a PR): they keep it and their tracker link, and resume on the same branch
// through requeue.
func (l *Loop) reconcileFailedOrders() error {
	var failures []reconciledFailure
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		if order.Status != state.OrderFailed || order.HasDeliveryWork() {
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
		if !monitor.SessionAlive(l.runtimeDir, sessionID) {
			continue
		}
		nextTargets[target] = sessionID
		nextSessions = append(nextSessions, sessionID)
	}
	l.cooks.adoptedTargets = nextTargets
	l.cooks.adoptedSessions = nextSessions
}

// adoptedSession is a minimal SessionHandle for a cook whose dispatcher
// session no longer exists, such as a stage force-completed by advance.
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
