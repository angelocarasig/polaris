package reducer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// OrderEditedPayload is the payload of an order_edited event. Empty fields
// are left unchanged. StageIndex must name the order's editable stage (see
// EditableStageIndex).
type OrderEditedPayload struct {
	OrderID    string `json:"order_id"`
	StageIndex int    `json:"stage_index"`
	Title      string `json:"title,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	TaskKey    string `json:"task_key,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	Skill      string `json:"skill,omitempty"`
}

// OrderCancelledPayload is the payload of an order_cancelled event.
type OrderCancelledPayload struct {
	OrderID string `json:"order_id"`
	Reason  string `json:"reason"`
}

// OrderRequeuedPayload is the payload of an order_requeued event.
type OrderRequeuedPayload struct {
	OrderID string `json:"order_id"`
}

// OrdersReorderedPayload is the payload of an orders_reordered event. The
// listed orders take sequences 0..n-1 in list order; unlisted orders follow
// in their existing relative order.
type OrdersReorderedPayload struct {
	OrderIDs []string `json:"order_ids"`
}

// StageAddedPayload is the payload of a stage_added event. The stage is
// inserted after the order's last stage that has left pending (see
// stageInsertIndex).
type StageAddedPayload struct {
	OrderID string          `json:"order_id"`
	Stage   state.StageNode `json:"stage"`
}

// OrderRemovedPayload is the payload of an order_removed event.
type OrderRemovedPayload struct {
	OrderID string `json:"order_id"`
	Reason  string `json:"reason"`
}

// EditableStageIndex returns the index of the stage an order_edited event may
// change: the first pending stage, provided no stage before it is busy.
// It returns -1 when the order can't be edited.
func EditableStageIndex(order state.OrderNode) int {
	if !orderAcceptsControlChanges(order.Status) {
		return -1
	}
	for i, stage := range order.Stages {
		switch {
		case stage.Status == state.StagePending:
			return i
		case stage.Status.IsTerminal():
			continue
		default:
			return -1
		}
	}
	return -1
}

// orderAcceptsControlChanges reports whether control commands may change an
// order's stages. Orders in review or landing wait on an external decision
// and can't be amended; completed and cancelled orders are finished.
func orderAcceptsControlChanges(status state.OrderLifecycleStatus) bool {
	switch status {
	case state.OrderPending, state.OrderActive, state.OrderFailed:
		return true
	default:
		return false
	}
}

func reduceOrderEdited(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderEditedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_edited: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, ok := current.Orders[orderID]
	if !ok || EditableStageIndex(order) != payload.StageIndex {
		return current, nil, nil
	}

	edited := order
	edited.Stages = cloneStageNodes(order.Stages)
	stage := &edited.Stages[payload.StageIndex]
	setIfNonEmpty(&edited.Title, payload.Title)
	setIfNonEmpty(&stage.Prompt, payload.Prompt)
	setIfNonEmpty(&stage.TaskKey, payload.TaskKey)
	setIfNonEmpty(&stage.Provider, payload.Provider)
	setIfNonEmpty(&stage.Model, payload.Model)
	setIfNonEmpty(&stage.Skill, payload.Skill)
	if edited.Title == order.Title && sameStageDefinition(*stage, order.Stages[payload.StageIndex]) {
		return current, nil, nil
	}

	next := current.Clone()
	edited.UpdatedAt = event.Timestamp
	next.Orders[orderID] = edited
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func setIfNonEmpty(dst *string, value string) {
	if value = strings.TrimSpace(value); value != "" {
		*dst = value
	}
}

func reduceOrderCancelled(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderCancelledPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_cancelled: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, ok := current.Orders[orderID]
	if !ok || order.Status == state.OrderCompleted || order.Status == state.OrderCancelled {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[orderID]
	worktreeName := ""
	for i := range order.Stages {
		if name := latestWorktreeName(order.Stages[i]); name != "" {
			worktreeName = name
		}
		if order.Stages[i].Status.IsTerminal() {
			continue
		}
		order.Stages[i].Status = state.StageCancelled
	}
	settleOrderAttempts(&order, event.Timestamp)
	order.Status = state.OrderCancelled
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effect, err := makeEffect(event, 0, EffectCleanup, map[string]any{
		"order_id":      orderID,
		"worktree_name": worktreeName,
		"reason":        strings.TrimSpace(payload.Reason),
	})
	if err != nil {
		return current, nil, fmt.Errorf("reduce order_cancelled cleanup: %w", err)
	}
	return next, []Effect{effect}, nil
}

func reduceOrderRequeued(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderRequeuedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_requeued: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, ok := current.Orders[orderID]
	if !ok {
		return current, nil, nil
	}
	switch order.Status {
	case state.OrderPending, state.OrderActive, state.OrderFailed, state.OrderCancelled:
	default:
		return current, nil, nil
	}
	// A cancelled delivery order's branch is queued for deletion and its PR
	// is closed, so there is nothing to resume. A failed one keeps both. A
	// cancelled order that never got a branch requeues like any other.
	if order.Status == state.OrderCancelled && HasOrderBranch(order) {
		return current, nil, nil
	}
	reset := false
	for _, stage := range order.Stages {
		if stage.Status == state.StageFailed || stage.Status == state.StageCancelled {
			reset = true
			break
		}
	}
	if !reset && order.Status != state.OrderFailed && order.Status != state.OrderCancelled {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[orderID]
	for i := range order.Stages {
		switch order.Stages[i].Status {
		case state.StageFailed, state.StageCancelled:
			order.Stages[i].Status = state.StagePending
		}
	}
	order.Status = state.OrderPending
	// The requeued order resumes on its branch as it stands; land rebases
	// it later, and the next main_advanced catches it up.
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reduceOrdersReordered(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrdersReorderedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce orders_reordered: %w", err)
	}

	ordered := make([]string, 0, len(current.Orders))
	listed := make(map[string]struct{}, len(payload.OrderIDs))
	for _, raw := range payload.OrderIDs {
		id := strings.TrimSpace(raw)
		if _, ok := current.Orders[id]; !ok {
			continue
		}
		if _, dup := listed[id]; dup {
			continue
		}
		listed[id] = struct{}{}
		ordered = append(ordered, id)
	}
	if len(ordered) == 0 {
		return current, nil, nil
	}
	ordered = append(ordered, unlistedBySequence(current, listed)...)

	changed := false
	for sequence, id := range ordered {
		if current.Orders[id].Sequence != sequence {
			changed = true
			break
		}
	}
	if !changed {
		return current, nil, nil
	}

	next := current.Clone()
	for sequence, id := range ordered {
		order := next.Orders[id]
		if order.Sequence == sequence {
			continue
		}
		order.Sequence = sequence
		order.UpdatedAt = event.Timestamp
		next.Orders[id] = order
	}
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// unlistedBySequence returns the IDs of orders not in listed, sorted by
// sequence and then ID, the same order projections use.
func unlistedBySequence(s state.State, listed map[string]struct{}) []string {
	rest := make([]state.OrderNode, 0, len(s.Orders))
	for id, order := range s.Orders {
		if _, ok := listed[id]; ok {
			continue
		}
		rest = append(rest, order)
	}
	slices.SortFunc(rest, func(a, b state.OrderNode) int {
		if a.Sequence != b.Sequence {
			return a.Sequence - b.Sequence
		}
		return strings.Compare(a.OrderID, b.OrderID)
	})
	ids := make([]string, 0, len(rest))
	for _, order := range rest {
		ids = append(ids, order.OrderID)
	}
	return ids
}

func reduceStageAdded(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload StageAddedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce stage_added: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	order, ok := current.Orders[orderID]
	if !ok || !orderAcceptsControlChanges(order.Status) {
		return current, nil, nil
	}
	added := freshStages([]state.StageNode{payload.Stage})[0]
	added.Status = state.StagePending
	if strings.TrimSpace(added.TaskKey) == "" {
		return current, nil, nil
	}

	insertAt := stageInsertIndex(order.Stages)
	// Re-applying the same event finds its stage already in place.
	if insertAt < len(order.Stages) {
		existing := order.Stages[insertAt]
		if existing.Status == state.StagePending && sameStageDefinition(existing, added) {
			return current, nil, nil
		}
	}

	stages := cloneStageNodes(order.Stages[:insertAt])
	stages = append(stages, added)
	stages = append(stages, cloneStageNodes(order.Stages[insertAt:])...)
	for i := range stages {
		stages[i].StageIndex = i
	}

	next := current.Clone()
	order = next.Orders[orderID]
	order.Stages = stages
	if order.Status == state.OrderFailed {
		// The new stage makes a failed order dispatchable again.
		order.Status = state.OrderPending
	}
	order.UpdatedAt = event.Timestamp
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// stageInsertIndex returns where stage_added puts its stage: after the last
// stage that has left pending, so in front of the stages still to run. A
// dispatched stage's index never moves: its session completes the stage at
// the index it was dispatched for.
func stageInsertIndex(stages []state.StageNode) int {
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Status != state.StagePending {
			return i + 1
		}
	}
	return 0
}

func reduceOrderRemoved(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderRemovedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_removed: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	if _, ok := current.Orders[orderID]; !ok {
		return current, nil, nil
	}

	next := current.Clone()
	delete(next.Orders, orderID)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}
