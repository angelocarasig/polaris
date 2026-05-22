package reducer

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// OrderCreatedPayload is the payload of an order_created event. It creates a
// new order, or replaces an existing order that has reached a terminal status.
type OrderCreatedPayload struct {
	OrderID   string            `json:"order_id"`
	Title     string            `json:"title"`
	Plan      []string          `json:"plan"`
	Rationale string            `json:"rationale"`
	Stages    []state.StageNode `json:"stages"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	// TrackerRef is the tracker issue the order delivers: the mise backlog
	// item whose id is the order ID. Zero for orders with no issue.
	TrackerRef state.TrackerRef `json:"tracker_ref,omitzero"`
}

// OrderAmendedPayload is the payload of an order_amended event. It rewrites
// the not-yet-started tail of a pending or active order, keeping its
// completed prefix and, when the proposal still contains it, its current
// stage.
type OrderAmendedPayload struct {
	OrderID   string            `json:"order_id"`
	Title     string            `json:"title"`
	Plan      []string          `json:"plan"`
	Rationale string            `json:"rationale"`
	Stages    []state.StageNode `json:"stages"`
}

func reduceOrderCreated(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_created: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	if orderID == "" {
		return current, nil, nil
	}
	existing, exists := current.Orders[orderID]
	if exists && !existing.Status.IsTerminal() {
		// Duplicate create of a live order is a no-op; amendments go through
		// order_amended.
		return current, nil, nil
	}

	next := current.Clone()
	if next.Orders == nil {
		next.Orders = make(map[string]state.OrderNode)
	}
	sequence := nextOrderSequence(current)
	if exists {
		// Replacing a terminal order keeps its queue position.
		sequence = existing.Sequence
		delete(next.PendingReviews, orderID)
	}

	order := state.OrderNode{
		OrderID:   orderID,
		Sequence:  sequence,
		Title:     strings.TrimSpace(payload.Title),
		Plan:      slices.Clone(payload.Plan),
		Rationale: strings.TrimSpace(payload.Rationale),
		Status:    state.OrderPending,
		Stages:    freshStages(payload.Stages),
		CreatedAt: event.Timestamp,
		UpdatedAt: event.Timestamp,
		Metadata:  payload.Metadata,
	}
	if ref := payload.TrackerRef; strings.TrimSpace(ref.Key) != "" {
		order.Delivery = &state.OrderDeliveryNode{Tracker: ref}
	}
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reduceOrderAmended(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload OrderAmendedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_amended: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	existing, exists := current.Orders[orderID]
	if !exists {
		return current, nil, nil
	}
	switch existing.Status {
	case state.OrderPending, state.OrderActive:
	default:
		return current, nil, nil
	}

	stages, ok := amendedStages(existing.Stages, freshStages(payload.Stages))
	if !ok {
		return current, nil, nil
	}
	amended := existing
	amended.Title = strings.TrimSpace(payload.Title)
	amended.Plan = slices.Clone(payload.Plan)
	amended.Rationale = strings.TrimSpace(payload.Rationale)
	amended.Stages = stages
	if sameAmendableOrder(existing, amended) {
		return current, nil, nil
	}

	next := current.Clone()
	amended.UpdatedAt = event.Timestamp
	next.Orders[orderID] = amended
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// amendedStages merges a proposed stage list into an order's existing stages.
// The completed prefix before the current stage is always kept. If the
// proposal contains a stage identical to the current one, the current stage
// (with its attempts and status) is kept and the proposal's stages after it
// follow. Otherwise the proposal replaces everything from the current stage
// on, skipping any proposal stages that repeat the completed prefix.
func amendedStages(existing []state.StageNode, incoming []state.StageNode) ([]state.StageNode, bool) {
	currentIndex := currentStageIndex(existing)
	if currentIndex < 0 {
		return nil, false
	}
	current := existing[currentIndex]

	merged := cloneStageNodes(existing[:currentIndex])
	if matchIndex := firstMatchingStage(incoming, current); matchIndex >= 0 {
		merged = append(merged, cloneStageNodes([]state.StageNode{current})...)
		merged = append(merged, incoming[matchIndex+1:]...)
	} else {
		shared := matchingStagePrefixLen(existing[:currentIndex], incoming)
		merged = append(merged, incoming[shared:]...)
	}
	if len(merged) == 0 {
		return nil, false
	}
	for i := range merged {
		merged[i].StageIndex = i
	}
	return merged, true
}

// currentStageIndex returns the index of the first stage that has not reached
// a terminal status, or -1 when every stage is terminal.
func currentStageIndex(stages []state.StageNode) int {
	for i := range stages {
		if !stages[i].Status.IsTerminal() {
			return i
		}
	}
	return -1
}

func firstMatchingStage(stages []state.StageNode, target state.StageNode) int {
	for i := range stages {
		if sameStageDefinition(stages[i], target) {
			return i
		}
	}
	return -1
}

func matchingStagePrefixLen(prefix []state.StageNode, incoming []state.StageNode) int {
	limit := min(len(prefix), len(incoming))
	for i := 0; i < limit; i++ {
		if !sameStageDefinition(prefix[i], incoming[i]) {
			return i
		}
	}
	return limit
}

// sameStageDefinition compares the scheduler-defined fields of two stages,
// ignoring index, lifecycle status and execution history.
func sameStageDefinition(a, b state.StageNode) bool {
	return a.TaskKey == b.TaskKey &&
		a.Prompt == b.Prompt &&
		a.Skill == b.Skill &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Runtime == b.Runtime &&
		a.ExtraPrompt == b.ExtraPrompt &&
		sameExtra(a.Extra, b.Extra)
}

func sameExtra(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || string(value) != string(other) {
			return false
		}
	}
	return true
}

func sameAmendableOrder(a, b state.OrderNode) bool {
	if a.Title != b.Title || a.Rationale != b.Rationale || !slices.Equal(a.Plan, b.Plan) {
		return false
	}
	return slices.EqualFunc(a.Stages, b.Stages, func(x, y state.StageNode) bool {
		return sameStageDefinition(x, y) && x.Status == y.Status && len(x.Attempts) == len(y.Attempts)
	})
}

// freshStages returns proposal stages with sequential indexes, a pending
// status where none was given, and no execution history.
func freshStages(stages []state.StageNode) []state.StageNode {
	out := make([]state.StageNode, 0, len(stages))
	for i, stage := range stages {
		stage.StageIndex = i
		if stage.Status == "" {
			stage.Status = state.StagePending
		}
		stage.Attempts = nil
		out = append(out, stage)
	}
	return out
}

func cloneStageNodes(stages []state.StageNode) []state.StageNode {
	out := make([]state.StageNode, len(stages))
	for i, stage := range stages {
		stage.Attempts = slices.Clone(stage.Attempts)
		out[i] = stage
	}
	return out
}

func nextOrderSequence(s state.State) int {
	if len(s.Orders) == 0 {
		return 0
	}
	highest := -1
	for _, order := range s.Orders {
		highest = max(highest, order.Sequence)
	}
	return highest + 1
}
