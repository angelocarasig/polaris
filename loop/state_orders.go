package loop

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
)

func (l *Loop) loadOrdersState() error {
	orders, err := readOrders(l.deps.OrdersFile)
	if err != nil {
		return err
	}
	l.orders = cloneOrdersFile(orders)
	l.ordersLoaded = true
	return nil
}

func (l *Loop) currentOrders() (OrdersFile, error) {
	if !l.ordersLoaded {
		if err := l.loadOrdersState(); err != nil {
			return OrdersFile{}, err
		}
	}
	return cloneOrdersFile(l.orders), nil
}

func (l *Loop) writeOrdersState(orders OrdersFile) error {
	l.orders = cloneOrdersFile(orders)
	l.ordersLoaded = true
	if err := l.ensureCanonicalLoadedFromBridge(); err != nil {
		return err
	}
	if l.canonicalLoaded {
		l.syncCanonicalStateFromOrders(l.orders)
		if err := l.persistCanonicalCheckpoint(); err != nil {
			return err
		}
	}
	return l.writeProjectionState()
}

// refreshLegacyMirror rebuilds the in-memory legacy orders copy from canonical
// state. It is a bridge until the legacy copy is deleted (plan 120 phase 19):
// call it after every canonical order event so readers of l.orders see the
// event's result.
func (l *Loop) refreshLegacyMirror() {
	l.orders = projection.LegacyOrdersFile(l.canonical)
	l.ordersLoaded = true
}

// emitOrderEvent applies an order lifecycle event to canonical state and
// refreshes the legacy mirror from the result. Callers write the projection
// files once their batch of events is applied.
func (l *Loop) emitOrderEvent(eventType ingest.EventType, payload any) error {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	if err := l.emitEventChecked(eventType, payload); err != nil {
		return fmt.Errorf("apply %s: %w", eventType, err)
	}
	l.refreshLegacyMirror()
	return nil
}

// emitOrderEventApplied is emitOrderEvent that also reports whether the event
// changed canonical state. Handlers that find nothing to do leave
// LastEventID untouched.
func (l *Loop) emitOrderEventApplied(eventType ingest.EventType, payload any) (bool, error) {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return false, err
	}
	before := l.canonical.LastEventID
	if err := l.emitOrderEvent(eventType, payload); err != nil {
		return false, err
	}
	return l.canonical.LastEventID != before, nil
}

// ensureCanonicalLoaded loads canonical state from its snapshot, or
// bootstraps it from the legacy files, if it isn't loaded yet.
func (l *Loop) ensureCanonicalLoaded() error {
	if l.canonicalLoaded {
		return nil
	}
	return l.loadOrBootstrapCanonical()
}

// canonicalOrder returns the canonical order with the given ID.
func (l *Loop) canonicalOrder(orderID string) (state.OrderNode, bool, error) {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return state.OrderNode{}, false, err
	}
	order, ok := l.canonical.Orders[strings.TrimSpace(orderID)]
	return order, ok, nil
}

// emitOrderCreated creates order, or replaces it if its canonical copy is
// terminal. A create for a live order is a no-op.
func (l *Loop) emitOrderCreated(order Order) error {
	return l.emitOrderEvent(ingest.EventOrderCreated, orderCreatedPayload(order, l.registry))
}

// emitOrderAmended amends a live order's stages and metadata from a new
// scheduler proposal.
func (l *Loop) emitOrderAmended(order Order) error {
	return l.emitOrderEvent(ingest.EventOrderAmended, orderAmendedPayload(order, l.registry))
}

func orderCreatedPayload(order Order, reg taskreg.Registry) reducer.OrderCreatedPayload {
	return reducer.OrderCreatedPayload{
		OrderID:   strings.TrimSpace(order.ID),
		Title:     strings.TrimSpace(order.Title),
		Plan:      slices.Clone(order.Plan),
		Rationale: strings.TrimSpace(order.Rationale),
		Stages:    canonicalStageNodes(order.Stages, reg),
	}
}

func orderAmendedPayload(order Order, reg taskreg.Registry) reducer.OrderAmendedPayload {
	return reducer.OrderAmendedPayload{
		OrderID:   strings.TrimSpace(order.ID),
		Title:     strings.TrimSpace(order.Title),
		Plan:      slices.Clone(order.Plan),
		Rationale: strings.TrimSpace(order.Rationale),
		Stages:    canonicalStageNodes(order.Stages, reg),
	}
}

// canonicalStageNodes converts scheduler stages into canonical stage nodes,
// using the same field normalization as the legacy sync. Each stage's Kind is
// copied from its skill's stage_kind in the registry.
func canonicalStageNodes(stages []Stage, reg taskreg.Registry) []state.StageNode {
	nodes := make([]state.StageNode, 0, len(stages))
	for i, stage := range stages {
		nodes = append(nodes, state.StageNode{
			StageIndex:  i,
			TaskKey:     strings.TrimSpace(stage.TaskKey),
			Prompt:      strings.TrimSpace(stage.Prompt),
			Status:      legacyStageStatusToCanonical(stage.Status),
			Skill:       strings.TrimSpace(stage.Skill),
			Provider:    strings.TrimSpace(stage.Provider),
			Model:       strings.TrimSpace(stage.Model),
			Runtime:     nonEmpty(stage.Runtime, "process"),
			Extra:       cloneLegacyExtra(stage.Extra),
			ExtraPrompt: strings.TrimSpace(stage.ExtraPrompt),
			Kind:        stageKindFor(stage, reg),
		})
	}
	return nodes
}

// stageKindFor returns the stage_kind of the stage's task type, or empty
// (work) when the task type is unregistered or has no stage_kind.
func stageKindFor(stage Stage, reg taskreg.Registry) state.StageKind {
	tt, ok := reg.ResolveStage(taskreg.StageInput{
		TaskKey: stage.TaskKey,
		Skill:   stage.Skill,
	})
	if !ok {
		return ""
	}
	return tt.StageKind
}

func (l *Loop) writeProjectedMirrorState(orders OrdersFile) error {
	l.orders = cloneOrdersFile(orders)
	l.ordersLoaded = true
	return l.writeProjectionState()
}

func (l *Loop) ensureCanonicalLoadedFromBridge() error {
	if l.canonicalLoaded {
		return nil
	}
	pendingReview := make([]PendingReviewItem, 0, len(l.cooks.pendingReview))
	for _, pending := range l.cooks.pendingReview {
		if pending == nil {
			continue
		}
		pendingReview = append(pendingReview, PendingReviewItem{
			OrderID:      pending.orderID,
			StageIndex:   pending.stageIndex,
			TaskKey:      pending.stage.TaskKey,
			Prompt:       pending.stage.Prompt,
			Provider:     pending.stage.Provider,
			Model:        pending.stage.Model,
			Runtime:      pending.stage.Runtime,
			Skill:        pending.stage.Skill,
			Plan:         append([]string(nil), pending.plan...),
			WorktreeName: pending.worktreeName,
			WorktreePath: pending.worktreePath,
			SessionID:    pending.sessionID,
			Reason:       pending.reason,
		})
	}
	now := timeNowUTC(l.deps.Now)
	l.canonical = synthesizeCanonicalState(l.orders, pendingReview, state.RunMode(l.config.Mode), now, l.registry)
	l.effectLedger = reducer.NewEffectLedger()
	l.eventCounter.Store(0)
	l.canonicalLoaded = true
	return l.persistCanonicalCheckpoint()
}

func (l *Loop) mutateOrdersState(mutator func(*OrdersFile) (bool, error)) error {
	orders, err := l.currentOrders()
	if err != nil {
		return err
	}
	changed, err := mutator(&orders)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if err := l.writeOrdersState(orders); err != nil {
		return err
	}
	return nil
}

func (l *Loop) mutateProjectedMirrorState(mutator func(*OrdersFile) (bool, error)) error {
	orders, err := l.currentOrders()
	if err != nil {
		return err
	}
	changed, err := mutator(&orders)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return l.writeProjectedMirrorState(orders)
}

func (l *Loop) ensureOrderStageStatus(orderID string, stageIndex int, status orderx.StageStatus) error {
	if orderID == "" {
		return fmt.Errorf("order id not set")
	}
	return l.mutateProjectedMirrorState(func(orders *OrdersFile) (bool, error) {
		for i := range orders.Orders {
			if orders.Orders[i].ID != orderID {
				continue
			}
			if stageIndex >= 0 && stageIndex < len(orders.Orders[i].Stages) {
				orders.Orders[i].Stages[stageIndex].Status = status
			}
			return true, nil
		}
		return true, nil
	})
}

// flushState writes all externally visible runtime artifacts atomically in a
// fixed order.
func (l *Loop) flushState() error {
	if err := l.writeProjectionState(); err != nil {
		return fmt.Errorf("flush projection: %w", err)
	}
	if l.TestFlushBarrier != nil {
		l.TestFlushBarrier()
	}
	if err := l.writePendingReview(); err != nil {
		return fmt.Errorf("flush pending review: %w", err)
	}
	if l.TestFlushBarrier != nil {
		l.TestFlushBarrier()
	}
	if err := l.writeLastAppliedSeq(); err != nil {
		return fmt.Errorf("flush last-applied-seq: %w", err)
	}
	return nil
}

func (l *Loop) writeProjectionState() error {
	if err := l.ensureCanonicalLoadedFromBridge(); err != nil {
		return err
	}
	if !l.canonicalLoaded {
		return nil
	}
	bundle, err := projection.Project(l.canonical, mode.ModeState{
		EffectiveMode: l.canonical.Mode,
		Epoch:         l.canonical.ModeEpoch,
	})
	if err != nil {
		return err
	}
	return projection.WriteProjectionFiles(l.stateOutputDir(), bundle)
}

func (l *Loop) stateOutputDir() string {
	if l.runtimeDir != "" {
		return l.runtimeDir
	}
	if l.deps.OrdersFile != "" {
		return filepath.Dir(l.deps.OrdersFile)
	}
	return ""
}
