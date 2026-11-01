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
	// HoldPR starts the order with its PR held: its issue carries the
	// hold label.
	HoldPR bool `json:"hold_pr"`
	// PRState is the state of the PR of the failed order this replaces, as
	// the loop read it from GitHub: PRStateOpen, PRStateClosed or
	// PRStateMerged; empty when there was none to read.
	PRState string `json:"pr_state"`
}

// The states of a failed order's PR the loop reads from GitHub before
// requeueing it, carried by order_created and order_requeued.
const (
	PRStateOpen   = "open"
	PRStateClosed = "closed"
	PRStateMerged = "merged"
)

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
	// A terminal order with a branch or PR is never replaced by a fresh
	// one, which would lose them. A failed one is requeued in place on
	// them, with the proposal as its next run, unless its PR merged on
	// GitHub (changing nothing, as for a completed one) or was closed
	// (replaced fresh below, as a cancelled one is). A completed one's PR
	// merged: new work cannot run on its branch, so the create changes
	// nothing. The loop refuses both merged cases first. A cancelled one's
	// branch is queued for deletion and its PR closed, so nothing open is
	// lost: it is replaced below.
	if exists && existing.HasDeliveryWork() {
		switch {
		case existing.Status == state.OrderCompleted:
			return current, nil, nil
		case existing.Status == state.OrderFailed && payload.PRState == PRStateMerged:
			return current, nil, nil
		case existing.Status == state.OrderFailed && payload.PRState != PRStateClosed:
			return requeueWithProposal(current, existing, payload, event), nil, nil
		}
	}

	next := current.Clone()
	if next.Orders == nil {
		next.Orders = make(map[string]state.OrderNode)
	}
	sequence := nextOrderSequence(current)
	if exists {
		// Replacing a terminal order keeps its queue position.
		sequence = existing.Sequence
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
	ref := payload.TrackerRef
	if strings.TrimSpace(ref.Key) == "" && exists && existing.Delivery != nil {
		// A replaced order keeps its tracker link when the proposal has none.
		ref = existing.Delivery.Tracker
	}
	if strings.TrimSpace(ref.Key) != "" {
		order.Delivery = &state.OrderDeliveryNode{Tracker: ref, HoldPR: payload.HoldPR}
	}
	next.Orders[orderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// requeueWithProposal requeues failed, an order with a branch or PR the
// scheduler proposed again, on them, as order_requeued does: it resumes
// on its branch as it stands, keeping its delivery, agents, driver, queue
// position and creation time, and taking the proposal's tracker link when
// it had none. The proposal's title, plan, rationale and stages are its
// next run.
func requeueWithProposal(current state.State, failed state.OrderNode, payload OrderCreatedPayload, event ingest.StateEvent) state.State {
	next := current.Clone()
	order := next.Orders[failed.OrderID]
	if strings.TrimSpace(order.Delivery.Tracker.Key) == "" && strings.TrimSpace(payload.TrackerRef.Key) != "" {
		delivery := *order.Delivery
		delivery.Tracker = payload.TrackerRef
		order.Delivery = &delivery
	}
	order.Title = strings.TrimSpace(payload.Title)
	order.Plan = slices.Clone(payload.Plan)
	order.Rationale = strings.TrimSpace(payload.Rationale)
	order.Stages = freshStages(payload.Stages)
	order.Metadata = payload.Metadata
	order.Status = state.OrderPending
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[failed.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next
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
