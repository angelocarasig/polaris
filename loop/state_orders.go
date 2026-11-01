package loop

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/tracker"
)

// ordersView returns canonical state's live orders in the legacy shape. It is
// a read-only view: orders.json is written only by writeProjectionState.
func (l *Loop) ordersView() (OrdersFile, error) {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return OrdersFile{}, err
	}
	return legacyOrdersView(l.canonical), nil
}

// requireCanonicalOrder loads canonical state and reports an error when it
// has no order with the given ID.
func (l *Loop) requireCanonicalOrder(orderID string) error {
	if _, ok, err := l.canonicalOrder(orderID); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("canonical order %q not found", strings.TrimSpace(orderID))
	}
	return nil
}

// emitOrderEvent applies an order lifecycle event to canonical state. Callers
// write the projection files once their batch of events is applied.
func (l *Loop) emitOrderEvent(eventType ingest.EventType, payload any) error {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	if err := l.emitEventChecked(eventType, payload); err != nil {
		return fmt.Errorf("apply %s: %w", eventType, err)
	}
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
	return l.emitOrderCreatedOnPR(order, "")
}

// emitOrderCreatedOnPR creates order, carrying prState, the state of the
// PR of the failed order it replaces as read from GitHub
// (failedOrderPRState), so the reducer requeues or replaces it.
func (l *Loop) emitOrderCreatedOnPR(order Order, prState string) error {
	payload := orderCreatedPayload(order, l.registry)
	payload.TrackerRef = l.backlogTrackerRef(payload.OrderID)
	payload.HoldPR = l.backlogHoldsPR(payload.OrderID)
	payload.PRState = prState
	return l.emitOrderEvent(ingest.EventOrderCreated, payload)
}

// backlogTrackerRef returns the tracker ref of the backlog issue whose key
// is orderID, or the zero ref when the order has no issue (schedule and
// infrastructure orders).
func (l *Loop) backlogTrackerRef(orderID string) state.TrackerRef {
	for _, issue := range l.backlog {
		if issue.Key == orderID && orderID != "" {
			return state.TrackerRef{
				Provider: trackerProvider(l.config),
				ID:       issue.ID,
				Key:      issue.Key,
				URL:      issue.URL,
			}
		}
	}
	return state.TrackerRef{}
}

// backlogHoldsPR reports whether the backlog issue whose key is orderID
// carries the hold label, so its order starts with the PR held.
func (l *Loop) backlogHoldsPR(orderID string) bool {
	for _, issue := range l.backlog {
		if issue.Key == orderID && orderID != "" {
			return tracker.HoldsPR(issue)
		}
	}
	return false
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
// using the same field normalization as the one-time import. Each stage's
// Kind is copied from its skill's stage_kind in the registry.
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

// flushState writes all externally visible runtime artifacts atomically in a
// fixed order.
func (l *Loop) flushState() error {
	if err := l.writeProjectionState(); err != nil {
		return fmt.Errorf("flush projection: %w", err)
	}
	if l.TestFlushBarrier != nil {
		l.TestFlushBarrier()
	}
	if err := l.writeLastAppliedSeq(); err != nil {
		return fmt.Errorf("flush last-applied-seq: %w", err)
	}
	return nil
}

// writeProjectionState writes orders.json and the other projection files from
// canonical state. It is the only writer of orders.json.
func (l *Loop) writeProjectionState() error {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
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
