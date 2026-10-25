package loop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
)

func (l *Loop) controlMode(value string) error {
	value = stringx.Normalize(value)
	switch value {
	case string(state.RunModeAuto), string(state.RunModeSupervised), string(state.RunModeManual):
		l.config.Mode = value

		// Emit V2 canonical state event for mode change.
		l.emitEvent(ingest.EventModeChanged, map[string]any{
			"mode":         value,
			"requested_by": "control",
			"reason":       "mode control command",
		})

		return nil
	default:
		return fmt.Errorf("unsupported mode value %q", value)
	}
}

// controlEnqueue creates a single-stage order. The order is normalized and
// given routing defaults exactly as a promoted scheduler order is.
func (l *Loop) controlEnqueue(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("enqueue requires order_id")
	}
	prompt := strings.TrimSpace(cmd.Prompt)
	taskKey := strings.TrimSpace(cmd.TaskKey)
	if taskKey == "" {
		taskKey = "execute"
	}
	existing, exists, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if exists && !existing.Status.IsTerminal() {
		return fmt.Errorf("order %q already exists", orderID)
	}

	incoming := OrdersFile{Orders: []Order{{
		ID:     orderID,
		Title:  titleFromPrompt(prompt, 8),
		Status: OrderStatusActive,
		Stages: []Stage{{
			TaskKey:  taskKey,
			Prompt:   prompt,
			Skill:    strings.TrimSpace(cmd.Skill),
			Provider: strings.TrimSpace(cmd.Provider),
			Model:    strings.TrimSpace(cmd.Model),
			Status:   StageStatusPending,
		}},
	}}}
	normalized, _, err := NormalizeAndValidateOrders(incoming, l.registry, l.config)
	if err != nil {
		return fmt.Errorf("enqueue: %w", err)
	}
	if len(normalized.Orders) == 0 {
		return fmt.Errorf("enqueue: order %q has no stage the task registry resolves", orderID)
	}
	normalized, _ = ApplyOrderRoutingDefaults(normalized, l.registry, l.config)

	if err := l.emitOrderCreated(normalized.Orders[0]); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlEditItem edits an order's title and its first pending stage.
func (l *Loop) controlEditItem(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("edit-item requires order_id")
	}
	if _, active := l.cooks.activeCooksByOrder[orderID]; active {
		return fmt.Errorf("order %q is currently cooking", orderID)
	}
	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if !ok || (order.Status.IsTerminal() && order.Status != state.OrderFailed) {
		return fmt.Errorf("order %q not found", orderID)
	}
	stageIndex := reducer.EditableStageIndex(order)
	if stageIndex < 0 {
		return fmt.Errorf("order %q has no editable stage", orderID)
	}

	prompt := strings.TrimSpace(cmd.Prompt)
	title := ""
	if prompt != "" {
		title = titleFromPrompt(prompt, 8)
	}
	if _, err := l.emitOrderEventApplied(ingest.EventOrderEdited, reducer.OrderEditedPayload{
		OrderID:    orderID,
		StageIndex: stageIndex,
		Title:      title,
		Prompt:     prompt,
		TaskKey:    strings.TrimSpace(cmd.TaskKey),
		Provider:   strings.TrimSpace(cmd.Provider),
		Model:      strings.TrimSpace(cmd.Model),
		Skill:      strings.TrimSpace(cmd.Skill),
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlSkip cancels an order's remaining stages and the order itself.
func (l *Loop) controlSkip(orderID string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("skip requires order_id")
	}
	if _, ok, err := l.canonicalOrder(orderID); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	if err := l.emitOrderEvent(ingest.EventOrderCancelled, reducer.OrderCancelledPayload{
		OrderID: orderID,
		Reason:  "skipped by control command",
	}); err != nil {
		return err
	}
	// The reducer cancelled the order's stages; the session still running
	// one of them must stop too, as on pr_closed.
	l.stopOrderCook(orderID, "order cancelled by control command, stopping cook")
	return l.writeProjectionState()
}

// controlRequeue resets an order's failed and cancelled stages to pending.
// A failed order's PR is read from GitHub first: merged is refused, as
// there is nothing to resume; closed requeues the order fresh, for a new
// PR; open resumes it on its branch and PR.
func (l *Loop) controlRequeue(orderID string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("requeue requires order_id")
	}
	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	prState, err := l.failedOrderPRState(order)
	if err != nil {
		return fmt.Errorf("order %q not requeued: %w", orderID, err)
	}
	if prState == reducer.PRStateMerged {
		return fmt.Errorf("order %q not requeued: its PR #%d merged on GitHub, so there is nothing to resume; schedule new work as a new order", orderID, order.Delivery.PRNumber)
	}
	applied, err := l.emitOrderEventApplied(ingest.EventOrderRequeued, reducer.OrderRequeuedPayload{OrderID: orderID, PRState: prState})
	if err != nil {
		return err
	}
	if !applied {
		return fmt.Errorf("order %q not in failed state", orderID)
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	_ = l.events.Emit(LoopEventOrderRequeued, OrderRequeuedPayload{
		OrderID: orderID,
	})
	return nil
}

// controlReorder moves an order to a new position in the visible queue.
func (l *Loop) controlReorder(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("reorder requires order_id")
	}
	newIndex := 0
	if v := strings.TrimSpace(cmd.Value); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("reorder: invalid index %q", v)
		}
		newIndex = n
	}
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}

	visible := legacyOrdersView(l.canonical).Orders
	ids := make([]string, 0, len(visible))
	for _, order := range visible {
		ids = append(ids, order.ID)
	}
	srcIdx := slices.Index(ids, orderID)
	if srcIdx < 0 {
		return fmt.Errorf("order %q not found", orderID)
	}
	targetIdx := min(max(newIndex, 0), len(ids)-1)
	if srcIdx == targetIdx {
		return nil
	}
	ids = slices.Delete(ids, srcIdx, srcIdx+1)
	ids = slices.Insert(ids, targetIdx, orderID)

	if err := l.emitOrderEvent(ingest.EventOrdersReordered, reducer.OrdersReorderedPayload{OrderIDs: ids}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

func (l *Loop) controlSetMaxConcurrency(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("set-max-concurrency requires value")
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("set-max-concurrency: invalid value %q", value)
	}
	if n < 1 {
		return fmt.Errorf("max_concurrency must be at least 1")
	}
	l.config.Concurrency.MaxConcurrency = n
	return nil
}
