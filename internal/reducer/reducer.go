package reducer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/tracker"
)

type reduceHandler func(state.State, ingest.StateEvent) (state.State, []Effect, error)

var reduceHandlers = map[ingest.EventType]reduceHandler{
	ingest.EventDispatchRequested:      reduceDispatchRequested,
	ingest.EventDispatchCompleted:      reduceDispatchCompleted,
	ingest.EventStageCompleted:         reduceStageCompleted,
	ingest.EventStageFailed:            reduceStageFailed,
	ingest.EventStageReviewParked:      reduceStageReviewParked,
	ingest.EventOrderCompleted:         reduceOrderCompleted,
	ingest.EventOrderFailed:            reduceOrderFailed,
	ingest.EventOrderCreated:           reduceOrderCreated,
	ingest.EventOrderAmended:           reduceOrderAmended,
	ingest.EventOrderEdited:            reduceOrderEdited,
	ingest.EventOrderCancelled:         reduceOrderCancelled,
	ingest.EventOrderRequeued:          reduceOrderRequeued,
	ingest.EventOrdersReordered:        reduceOrdersReordered,
	ingest.EventStageAdded:             reduceStageAdded,
	ingest.EventOrderRemoved:           reduceOrderRemoved,
	ingest.EventStageReset:             reduceStageReset,
	ingest.EventOrderArchived:          reduceOrderArchived,
	ingest.EventModeChanged:            reduceModeChanged,
	ingest.EventEffectCompleted:        reduceEffectCompleted,
	ingest.EventEffectFailed:           reduceEffectFailed,
	ingest.EventControlReceived:        reduceControlReceived,
	ingest.EventSchedulePromoted:       reduceSchedulePromoted,
	ingest.EventSessionAdopted:         reduceSessionAdopted,
	ingest.EventOrderBranchCreated:     reduceOrderBranchCreated,
	ingest.EventPROpened:               reducePROpened,
	ingest.EventPRUpdated:              reducePRUpdated,
	ingest.EventPRPublished:            reducePRPublished,
	ingest.EventPRMerged:               reducePRMerged,
	ingest.EventPRClosed:               reducePRClosed,
	ingest.EventIssueCancelledExternal: reduceIssueCancelledExternal,
	ingest.EventReviewApprovedExternal: reduceReviewApprovedExternal,
	ingest.EventReviewReworkExternal:   reduceReviewReworkExternal,
	ingest.EventReviewActionRequested:  reduceReviewActionRequested,
	ingest.EventReviewCommentPosted:    reduceReviewCommentPosted,
	ingest.EventPublishRetryRequested:  reducePublishRetryRequested,
	ingest.EventPRHoldSet:              reducePRHoldSet,
	ingest.EventMainAdvanced:           reduceMainAdvanced,
	ingest.EventRebaseCompleted:        reduceRebaseCompleted,
	ingest.EventRebaseConflicted:       reduceRebaseConflicted,
	ingest.EventIssueCreateRequested:   reduceIssueCreateRequested,
	ingest.EventAgentRequested:         reduceAgentRequested,
	ingest.EventAgentStarted:           reduceAgentEvent,
	ingest.EventAgentReported:          reduceAgentEvent,
	ingest.EventAgentFinished:          reduceAgentEvent,
	ingest.EventAgentFailed:            reduceAgentEvent,
	ingest.EventAgentStopped:           reduceAgentEvent,
	ingest.EventAgentSteered:           reduceAgentEvent,
	ingest.EventAgentResumed:           reduceAgentEvent,
	ingest.EventAgentReopened:          reduceAgentReopened,
	ingest.EventAgentDiscarded:         reduceAgentEvent,
	ingest.EventDriverReady:            reduceDriverReady,
	ingest.EventDriverParked:           reduceDriverParked,
	ingest.EventDriverEnded:            reduceDriverEnded,
	ingest.EventReviewSteered:          reduceReviewSteered,
	ingest.EventIssueDoneExternal:      reduceIssueDoneExternal,
	ingest.EventSimCapacitySet:         reduceSimCapacitySet,
	ingest.EventSimRequested:           reduceSimRequested,
	ingest.EventSimCloned:              reduceSimLeaseEvent,
	ingest.EventSimCloneFailed:         reduceSimLeaseEvent,
	ingest.EventSimLost:                reduceSimLeaseEvent,
	ingest.EventSimReleased:            reduceSimLeaseEvent,
}

// Reduce is the default reducer implementation.
func Reduce(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	eventType := ingest.EventType(event.Type)
	if !ingest.IsKnownEventType(eventType) {
		return current, nil, nil
	}
	handler, ok := reduceHandlers[eventType]
	if !ok {
		return current, nil, fmt.Errorf("event type has no reducer handler: %q", event.Type)
	}
	next, effects, err := handler(current, event)
	if err != nil {
		return current, nil, err
	}
	return reclaimSimLeases(stopAgentsOfEndedOrders(next, event), event), effects, nil
}

// DefaultReducer returns the canonical reducer function.
func DefaultReducer() Reducer {
	return Reduce
}

type orderStagePayload struct {
	OrderID      string `json:"order_id"`
	StageIndex   int    `json:"stage_index"`
	AttemptID    string `json:"attempt_id"`
	SessionID    string `json:"session_id"`
	WorktreeName string `json:"worktree_name"`
	Error        string `json:"error"`
	ExitCode     *int   `json:"exit_code"`
	// HeadSHA is the order branch head after the stage, for delivery orders.
	HeadSHA string `json:"head_sha"`
	// BaseSHA is the commit the order branch builds on after the stage,
	// when the stage moved it (an agent rebased the branch).
	BaseSHA string `json:"base_sha"`
	// LandOutcome is the outcome a failed land stage reported in its last
	// stage message.
	LandOutcome string `json:"land_outcome"`
}

type reviewPayload struct {
	OrderID      string   `json:"order_id"`
	StageIndex   int      `json:"stage_index"`
	AttemptID    string   `json:"attempt_id"`
	SessionID    string   `json:"session_id"`
	WorktreeName string   `json:"worktree_name"`
	WorktreePath string   `json:"worktree_path"`
	Reason       string   `json:"reason"`
	TaskKey      string   `json:"task_key"`
	Prompt       string   `json:"prompt"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	Runtime      string   `json:"runtime"`
	Skill        string   `json:"skill"`
	Plan         []string `json:"plan"`
}

type orderPayload struct {
	OrderID string `json:"order_id"`
}

type modePayload struct {
	Mode        string `json:"mode"`
	RequestedBy string `json:"requested_by"`
	Reason      string `json:"reason"`
}

type controlPayload struct {
	Command string `json:"command"`
	Mode    string `json:"mode"`
}

type schedulePromotedPayload struct {
	OrderID  string            `json:"order_id"`
	Stages   []state.StageNode `json:"stages"`
	Metadata map[string]string `json:"metadata"`
}

type sessionAdoptedPayload struct {
	OrderID    string `json:"order_id"`
	StageIndex int    `json:"stage_index"`
	AttemptID  string `json:"attempt_id"`
	SessionID  string `json:"session_id"`
}

func reduceDispatchRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderStagePayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce dispatch_requested: %w", err)
	}
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() || stage.Status.IsTerminal() {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]
	stage.Status = state.StageDispatching
	activateOrder(&order)
	order.UpdatedAt = event.Timestamp
	order.Stages[payload.StageIndex] = stage
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.add(EffectDispatch, map[string]any{
		"order_id":    payload.OrderID,
		"stage_index": payload.StageIndex,
		"attempt_id":  normalizedAttemptID(payload.AttemptID, event),
	}); err != nil {
		return current, nil, fmt.Errorf("reduce dispatch_requested: %w", err)
	}
	// Dispatching the first stage claims the order's tracker issue.
	if payload.StageIndex == 0 {
		if err := effects.trackerTransition(order, tracker.IssueInProgress); err != nil {
			return current, nil, fmt.Errorf("reduce dispatch_requested tracker claim: %w", err)
		}
	}
	return next, effects.effects, nil
}

func reduceDispatchCompleted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderStagePayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce dispatch_completed: %w", err)
	}
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() || stage.Status.IsTerminal() {
		return current, nil, nil
	}

	attemptID := normalizedAttemptID(payload.AttemptID, event)

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]
	stage.Status = state.StageRunning
	activateOrder(&order)
	order.UpdatedAt = event.Timestamp

	attempt := state.AttemptNode{
		AttemptID:    attemptID,
		SessionID:    payload.SessionID,
		Status:       state.AttemptRunning,
		StartedAt:    event.Timestamp,
		WorktreeName: payload.WorktreeName,
	}
	if idx, found := attemptIndexByID(stage.Attempts, attemptID); found {
		existing := stage.Attempts[idx]
		existing.SessionID = attempt.SessionID
		existing.Status = attempt.Status
		existing.StartedAt = attempt.StartedAt
		existing.WorktreeName = attempt.WorktreeName
		stage.Attempts[idx] = existing
	} else {
		stage.Attempts = append(stage.Attempts, attempt)
	}

	order.Stages[payload.StageIndex] = stage
	// The driver kept open in review took this stage: it is running a new
	// round, not ready until it says so again.
	if driver := order.Driver; driver != nil && payload.SessionID != "" && driver.SessionID == payload.SessionID {
		order.Driver = &state.DriverNode{SessionID: driver.SessionID, Status: state.AgentRunning}
	}
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reduceStageCompleted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderStagePayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce stage_completed: %w", err)
	}
	payload.StageIndex = dispatchedStageIndex(current, payload)
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() || stage.Status.IsTerminal() || staleAttemptResult(stage, payload.AttemptID) {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]
	order.UpdatedAt = event.Timestamp
	finalizeAttempt(&stage, payload, event, state.AttemptCompleted)
	if base, ok := stageLandedUpstream(order.Delivery, payload.HeadSHA, payload.BaseSHA); ok {
		stage.Status = completedStageStatus(stage)
		settleStageAttempts(&stage, event.Timestamp)
		order.Stages[payload.StageIndex] = stage
		next.Orders[payload.OrderID] = order
		return landedUpstream(next, payload.OrderID, base, event)
	}
	headMoved := false
	if headSHA := strings.TrimSpace(payload.HeadSHA); headSHA != "" && order.Delivery != nil {
		headMoved = headSHA != order.Delivery.HeadSHA
		recordStageBase(order.Delivery, headSHA, payload.BaseSHA)
		order.Delivery.HeadSHA = headSHA
	}

	// The stage's commit is already on the order branch, so the stage
	// completes and the order advances.
	stage.Status = completedStageStatus(stage)
	settleStageAttempts(&stage, event.Timestamp)
	order.Stages[payload.StageIndex] = stage

	effects := newEffectBatch(event)
	// main moved while the stage ran: rebase before anything else runs, and
	// settle the pipeline once the rebase reports.
	if owesRebase(order) {
		next.Orders[payload.OrderID] = order
		next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
		if err := effects.trackerWorkpad(order); err != nil {
			return current, nil, fmt.Errorf("reduce stage_completed tracker workpad: %w", err)
		}
		// Push the stage commit first, so the remote branch is at the head
		// the rebase's push lease names.
		if headMoved {
			if err := effects.pushStageCommit(order); err != nil {
				return current, nil, fmt.Errorf("reduce stage_completed push: %w", err)
			}
		}
		if err := effects.rebaseOrder(order, next.MainHeadSHA); err != nil {
			return current, nil, fmt.Errorf("reduce stage_completed rebase: %w", err)
		}
		return next, effects.effects, nil
	}

	finish := finishNone
	if allStagesTerminal(order) {
		finish = finishPipeline(&order, event)
	}

	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	if err := effects.pipelineFinished(order, finish); err != nil {
		return current, nil, fmt.Errorf("reduce stage_completed: %w", err)
	}
	// A new commit mid-pipeline opens the draft PR, or shows on it.
	if headMoved && finish == finishNone {
		if err := effects.pushStageCommit(order); err != nil {
			return current, nil, fmt.Errorf("reduce stage_completed push: %w", err)
		}
	}
	return next, effects.effects, nil
}

// pipelineFinished plans the effects of finish for order. An order going to
// review publishes its PR, which pushes the final commit itself; an order
// with nothing to review is done; any other order updates its workpad.
func (b *effectBatch) pipelineFinished(order state.OrderNode, finish pipelineFinish) error {
	switch finish {
	case finishReview:
		return b.reviewReady(order)
	case finishCompleted:
		if err := b.add(EffectWriteProjection, map[string]any{"order_id": order.OrderID}); err != nil {
			return fmt.Errorf("projection: %w", err)
		}
		if err := b.add(EffectAck, map[string]any{"order_id": order.OrderID}); err != nil {
			return fmt.Errorf("ack: %w", err)
		}
		if err := b.trackerWorkpad(order); err != nil {
			return fmt.Errorf("tracker workpad: %w", err)
		}
		// An order with nothing to review is done once its stages are.
		if err := b.trackerTransition(order, tracker.IssueDone); err != nil {
			return fmt.Errorf("tracker transition: %w", err)
		}
		return nil
	default:
		if err := b.trackerWorkpad(order); err != nil {
			return fmt.Errorf("tracker workpad: %w", err)
		}
		return nil
	}
}

func reduceStageFailed(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderStagePayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce stage_failed: %w", err)
	}
	payload.StageIndex = dispatchedStageIndex(current, payload)
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() || stage.Status.IsTerminal() {
		return current, nil, nil
	}
	if stage.Kind == state.StageKindLand && order.Delivery != nil {
		return reduceLandFailed(current, event, payload)
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]
	stage.Status = state.StageFailed
	order.UpdatedAt = event.Timestamp
	finalizeAttempt(&stage, payload, event, state.AttemptFailed)
	settleStageAttempts(&stage, event.Timestamp)
	order.Stages[payload.StageIndex] = stage
	order.Status = state.OrderFailed
	releaseSync(&order)
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if err := effects.add(EffectCleanup, map[string]any{
		"order_id":      payload.OrderID,
		"stage_index":   payload.StageIndex,
		"worktree_name": latestWorktreeName(stage),
	}); err != nil {
		return current, nil, fmt.Errorf("reduce stage_failed cleanup: %w", err)
	}
	if err := effects.trackerWorkpad(order); err != nil {
		return current, nil, fmt.Errorf("reduce stage_failed tracker workpad: %w", err)
	}
	return next, effects.effects, nil
}

func reduceOrderCompleted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_completed: %w", err)
	}
	order, ok := current.Orders[payload.OrderID]
	if !ok || order.Status.IsTerminal() {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	order.Status = state.OrderCompleted
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	e0, err := makeEffect(event, 0, EffectWriteProjection, map[string]any{"order_id": payload.OrderID})
	if err != nil {
		return current, nil, fmt.Errorf("reduce order_completed projection: %w", err)
	}
	e1, err := makeEffect(event, 1, EffectAck, map[string]any{"order_id": payload.OrderID})
	if err != nil {
		return current, nil, fmt.Errorf("reduce order_completed ack: %w", err)
	}
	return next, []Effect{e0, e1}, nil
}

func reduceOrderFailed(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload orderPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce order_failed: %w", err)
	}
	order, ok := current.Orders[payload.OrderID]
	if !ok || order.Status.IsTerminal() {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	order.Status = state.OrderFailed
	releaseSync(&order)
	order.UpdatedAt = event.Timestamp
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	e0, err := makeEffect(event, 0, EffectWriteProjection, map[string]any{"order_id": payload.OrderID})
	if err != nil {
		return current, nil, fmt.Errorf("reduce order_failed projection: %w", err)
	}
	e1, err := makeEffect(event, 1, EffectAck, map[string]any{"order_id": payload.OrderID})
	if err != nil {
		return current, nil, fmt.Errorf("reduce order_failed ack: %w", err)
	}
	return next, []Effect{e0, e1}, nil
}

func reduceModeChanged(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload modePayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce mode_changed: %w", err)
	}
	mode, ok := parseRunMode(payload.Mode)
	if !ok {
		return current, nil, nil
	}

	next := current.Clone()
	oldMode := next.Mode
	next.Mode = mode
	next.ModeEpoch++

	record := state.ModeTransitionRecord{
		FromMode:    oldMode,
		ToMode:      mode,
		Epoch:       next.ModeEpoch,
		RequestedBy: strings.TrimSpace(payload.RequestedBy),
		Reason:      strings.TrimSpace(payload.Reason),
		AppliedAt:   event.Timestamp,
	}
	next.ModeTransitions = append(next.ModeTransitions, record)

	if len(next.ModeTransitions) > state.MaxModeTransitionHistory {
		next.ModeTransitions = next.ModeTransitions[len(next.ModeTransitions)-state.MaxModeTransitionHistory:]
	}

	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reduceControlReceived(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload controlPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce control_received: %w", err)
	}

	switch stringx.Normalize(payload.Command) {
	case "mode_change":
		mode, ok := parseRunMode(payload.Mode)
		if !ok {
			return current, nil, nil
		}
		next := current.Clone()
		oldMode := next.Mode
		next.Mode = mode
		next.ModeEpoch++

		record := state.ModeTransitionRecord{
			FromMode:    oldMode,
			ToMode:      mode,
			Epoch:       next.ModeEpoch,
			RequestedBy: "control",
			Reason:      "control_received",
			AppliedAt:   event.Timestamp,
		}
		next.ModeTransitions = append(next.ModeTransitions, record)

		if len(next.ModeTransitions) > state.MaxModeTransitionHistory {
			next.ModeTransitions = next.ModeTransitions[len(next.ModeTransitions)-state.MaxModeTransitionHistory:]
		}

		next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
		return next, nil, nil
	default:
		// Unrecognized control command — no-op.
		return current, nil, nil
	}
}

func reduceSchedulePromoted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload schedulePromotedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce schedule_promoted: %w", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	if orderID == "" {
		return current, nil, nil
	}
	// Reject if order already exists.
	if _, exists := current.Orders[orderID]; exists {
		return current, nil, nil
	}

	next := current.Clone()
	if next.Orders == nil {
		next.Orders = make(map[string]state.OrderNode)
	}

	stages := payload.Stages
	if stages == nil {
		stages = []state.StageNode{}
	}
	// Ensure stage indexes are sequential starting at 0.
	for i := range stages {
		stages[i].StageIndex = i
		if stages[i].Status == "" {
			stages[i].Status = state.StagePending
		}
	}

	next.Orders[orderID] = state.OrderNode{
		OrderID:   orderID,
		Sequence:  len(next.Orders),
		Title:     strings.TrimSpace(payload.Metadata["title"]),
		Plan:      splitMetadataLines(payload.Metadata["plan"]),
		Rationale: strings.TrimSpace(payload.Metadata["rationale"]),
		Status:    state.OrderPending,
		Stages:    stages,
		CreatedAt: event.Timestamp,
		UpdatedAt: event.Timestamp,
		Metadata:  payload.Metadata,
	}
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func reduceSessionAdopted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload sessionAdoptedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce session_adopted: %w", err)
	}
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() || stage.Status.IsTerminal() {
		return current, nil, nil
	}

	attemptID := strings.TrimSpace(payload.AttemptID)
	sessionID := strings.TrimSpace(payload.SessionID)
	if attemptID == "" || sessionID == "" {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]

	if idx, found := attemptIndexByID(stage.Attempts, attemptID); found {
		stage.Attempts[idx].SessionID = sessionID
		stage.Attempts[idx].Status = state.AttemptRunning
	} else {
		stage.Attempts = append(stage.Attempts, state.AttemptNode{
			AttemptID: attemptID,
			SessionID: sessionID,
			Status:    state.AttemptRunning,
			StartedAt: event.Timestamp,
		})
	}

	switch stage.Status {
	case state.StagePending, state.StageDispatching:
		stage.Status = state.StageRunning
	}

	order.Stages[payload.StageIndex] = stage
	order.UpdatedAt = event.Timestamp
	activateOrder(&order)
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func splitMetadataLines(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func reduceStageReviewParked(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload reviewPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce stage_review_parked: %w", err)
	}
	order, stage, ok := current.LookupStage(payload.OrderID, payload.StageIndex)
	if !ok || order.Status.IsTerminal() {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[payload.OrderID]
	stage = order.Stages[payload.StageIndex]
	stage.Status = state.StageReview
	activateOrder(&order)
	order.UpdatedAt = event.Timestamp
	recordReviewAttempt(&stage, payload, event)
	order.Stages[payload.StageIndex] = stage
	next.Orders[payload.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func decodeEventPayload(event ingest.StateEvent, out any) error {
	if len(event.Payload) == 0 {
		return fmt.Errorf("event payload unavailable for type %q", event.Type)
	}
	if err := json.Unmarshal(event.Payload, out); err != nil {
		return fmt.Errorf("event payload unreadable for type %q: %w", event.Type, err)
	}
	return nil
}

func parseRunMode(raw string) (state.RunMode, bool) {
	normalized := stringx.Normalize(raw)
	switch state.RunMode(normalized) {
	case state.RunModeAuto, state.RunModeSupervised, state.RunModeManual:
		return state.RunMode(normalized), true
	default:
		return "", false
	}
}

func normalizedAttemptID(raw string, event ingest.StateEvent) string {
	id := strings.TrimSpace(raw)
	if id != "" {
		return id
	}
	return fmt.Sprintf("attempt-%d", event.ID)
}

func recordReviewAttempt(stage *state.StageNode, payload reviewPayload, event ingest.StateEvent) {
	attemptID := strings.TrimSpace(payload.AttemptID)
	if attemptID == "" {
		attemptID = fmt.Sprintf("review-%d", event.ID)
	}
	if idx, found := attemptIndexByID(stage.Attempts, attemptID); found {
		stage.Attempts[idx].SessionID = strings.TrimSpace(payload.SessionID)
		stage.Attempts[idx].Status = state.AttemptCompleted
		stage.Attempts[idx].CompletedAt = event.Timestamp
		stage.Attempts[idx].Reason = strings.TrimSpace(payload.Reason)
		if stage.Attempts[idx].WorktreeName == "" {
			stage.Attempts[idx].WorktreeName = strings.TrimSpace(payload.WorktreeName)
		}
		return
	}
	stage.Attempts = append(stage.Attempts, state.AttemptNode{
		AttemptID:    attemptID,
		SessionID:    strings.TrimSpace(payload.SessionID),
		Status:       state.AttemptCompleted,
		StartedAt:    event.Timestamp,
		CompletedAt:  event.Timestamp,
		WorktreeName: strings.TrimSpace(payload.WorktreeName),
		Reason:       strings.TrimSpace(payload.Reason),
	})
}

// dispatchedStageIndex returns the index of the stage a stage result's
// attempt was dispatched for. A result names its attempt, and the stage
// holding that attempt is the one its session ran, wherever the stage now
// sits. The payload's index is used when it holds the attempt, when the
// result names none (advance) or when no unfinished stage holds it.
func dispatchedStageIndex(current state.State, payload orderStagePayload) int {
	attemptID := strings.TrimSpace(payload.AttemptID)
	if attemptID == "" {
		return payload.StageIndex
	}
	order, ok := current.Orders[payload.OrderID]
	if !ok {
		return payload.StageIndex
	}
	if payload.StageIndex >= 0 && payload.StageIndex < len(order.Stages) {
		if _, found := attemptIndexByID(order.Stages[payload.StageIndex].Attempts, attemptID); found {
			return payload.StageIndex
		}
	}
	for i, stage := range order.Stages {
		if stage.Status.IsTerminal() {
			continue
		}
		if _, found := attemptIndexByID(stage.Attempts, attemptID); found {
			return i
		}
	}
	return payload.StageIndex
}

// completedStageStatus is the status a stage_completed leaves stage in: done
// only when one of its attempts completed a run. A stage with no attempt
// was never dispatched (ALE-9 had one, completed by a result meant for the
// stage before it), and one whose attempts all failed or were cancelled,
// such as a stage advanced after a restart cleared its run, ran nothing to
// completion: either is skipped, never done.
func completedStageStatus(stage state.StageNode) state.StageLifecycleStatus {
	for _, attempt := range stage.Attempts {
		if attempt.Status == state.AttemptCompleted {
			return state.StageCompleted
		}
	}
	return state.StageSkipped
}

// staleAttemptResult reports a result for an attempt the stage has moved
// past: one that already failed, with a later attempt after it. A session
// a restart gave up on can still report late; the stage belongs to its
// retry by then.
func staleAttemptResult(stage state.StageNode, attemptID string) bool {
	idx, found := attemptIndexByID(stage.Attempts, strings.TrimSpace(attemptID))
	return found && idx < len(stage.Attempts)-1 && stage.Attempts[idx].Status == state.AttemptFailed
}

func attemptIndexByID(attempts []state.AttemptNode, attemptID string) (int, bool) {
	for i := range attempts {
		if attempts[i].AttemptID == attemptID {
			return i, true
		}
	}
	return -1, false
}

func finalizeAttempt(stage *state.StageNode, payload orderStagePayload, event ingest.StateEvent, status state.AttemptStatus) {
	if len(stage.Attempts) == 0 {
		return
	}

	attemptIndex := -1
	if trimmed := strings.TrimSpace(payload.AttemptID); trimmed != "" {
		if idx, found := attemptIndexByID(stage.Attempts, trimmed); found {
			attemptIndex = idx
		}
	}
	if attemptIndex < 0 {
		attemptIndex = len(stage.Attempts) - 1
	}

	attempt := stage.Attempts[attemptIndex]
	// A run that failed or was cancelled stays so: a completion arriving
	// later, such as an advance, never rewrites it as a success.
	if status == state.AttemptCompleted && (attempt.Status == state.AttemptFailed || attempt.Status == state.AttemptCancelled) {
		return
	}
	attempt.Status = status
	attempt.CompletedAt = event.Timestamp
	if payload.ExitCode != nil {
		exitCode := *payload.ExitCode
		attempt.ExitCode = &exitCode
	}
	if strings.TrimSpace(payload.Error) != "" {
		attempt.Error = strings.TrimSpace(payload.Error)
	}
	if strings.TrimSpace(payload.WorktreeName) != "" {
		attempt.WorktreeName = strings.TrimSpace(payload.WorktreeName)
	}
	stage.Attempts[attemptIndex] = attempt
}

// settleStageAttempts finalizes every attempt of a terminal stage that is
// still launching or running, so a finished stage never shows a live
// attempt. finalizeAttempt settles only the attempt its event names; others
// are left behind, such as the adopted attempt a restart adds for a session
// already running. A completed stage's attempts complete and a failed
// stage's fail. A skipped or cancelled stage's are cancelled: the loop stops
// the sessions of an order it closes.
func settleStageAttempts(stage *state.StageNode, at time.Time) {
	if !stage.Status.IsTerminal() {
		return
	}
	status := state.AttemptCancelled
	switch stage.Status {
	case state.StageCompleted:
		status = state.AttemptCompleted
	case state.StageFailed:
		status = state.AttemptFailed
	}
	for i := range stage.Attempts {
		switch stage.Attempts[i].Status {
		case state.AttemptLaunching, state.AttemptRunning:
			stage.Attempts[i].Status = status
			stage.Attempts[i].CompletedAt = at
		}
	}
}

// settleOrderAttempts settles the attempts of each of order's terminal
// stages.
func settleOrderAttempts(order *state.OrderNode, at time.Time) {
	for i := range order.Stages {
		settleStageAttempts(&order.Stages[i], at)
	}
}

func latestWorktreeName(stage state.StageNode) string {
	if len(stage.Attempts) == 0 {
		return ""
	}
	for i := len(stage.Attempts) - 1; i >= 0; i-- {
		if name := strings.TrimSpace(stage.Attempts[i].WorktreeName); name != "" {
			return name
		}
	}
	return ""
}

func allStagesTerminal(order state.OrderNode) bool {
	for _, stage := range order.Stages {
		if !stage.Status.IsTerminal() {
			return false
		}
	}
	return true
}
