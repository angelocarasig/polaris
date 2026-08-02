package loop

import (
	"context"
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// controlAdvance force-completes the active stage of an order.
// Kills any running session, removes it from the active cook map, then
// constructs a synthetic cookHandle and calls advanceAndPersist for full
// completion side effects (events, tracker done on final stage).
func (l *Loop) controlAdvance(orderID string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("advance requires order_id")
	}

	// Kill the active session to prevent double-processing when it exits.
	if cook, ok := l.cooks.activeCooksByOrder[orderID]; ok {
		if err := cook.session.ForceKill(); err != nil {
			return fmt.Errorf("force kill active session for order %q failed: %w", orderID, err)
		}
		l.trackCookCompleted(cook, StageResult{
			SessionID:   cook.session.ID(),
			Status:      StageResultCancelled,
			CompletedAt: l.deps.Now(),
		})
		delete(l.cooks.activeCooksByOrder, orderID)
	}

	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	o, ok := legacyOrderView(l.canonical, orderID)
	if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	stageIdx, stage := activeStageForOrder(o)
	if stageIdx < 0 || stage == nil {
		return fmt.Errorf("order %q has no advanceable stage", orderID)
	}
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    orderID,
			stageIndex: stageIdx,
			stage:      *stage,
		},
		orderStatus: o.Status,
		session:     &adoptedSession{id: "", status: "completed"},
	}
	if err := l.emitOrderEvent(ingest.EventStageCompleted, map[string]any{
		"order_id":    orderID,
		"stage_index": stageIdx,
	}); err != nil {
		return err
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	return l.advanceAndPersist(context.Background(), cook)
}

// controlAddStage inserts a new stage into an existing order's pipeline.
// The stage goes after the last stage that has left pending, so a running
// stage keeps its index.
func (l *Loop) controlAddStage(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("add-stage requires order_id")
	}
	taskKey := strings.TrimSpace(cmd.TaskKey)
	if taskKey == "" {
		return fmt.Errorf("add-stage requires task_key")
	}

	order, ok, err := l.canonicalOrder(orderID)
	if err != nil {
		return err
	}
	if !ok || order.Status == state.OrderCompleted || order.Status == state.OrderCancelled {
		return fmt.Errorf("order %q not found", orderID)
	}

	// Build the stage as promotion builds a scheduled one: the skill is the
	// task key unless named, and the stage takes the routing defaults.
	routed, _ := ApplyOrderRoutingDefaults(OrdersFile{Orders: []Order{{
		ID:     orderID,
		Status: OrderStatusActive,
		Stages: []Stage{{
			TaskKey:     taskKey,
			Prompt:      strings.TrimSpace(cmd.Prompt),
			Skill:       nonEmpty(strings.TrimSpace(cmd.Skill), taskKey),
			Provider:    strings.TrimSpace(cmd.Provider),
			Model:       strings.TrimSpace(cmd.Model),
			Status:      StageStatusPending,
			ExtraPrompt: strings.TrimSpace(cmd.ExtraPrompt),
		}},
	}}}, l.registry, l.config)
	stage := canonicalStageNodes(routed.Orders[0].Stages, l.registry)[0]

	if err := l.emitOrderEvent(ingest.EventStageAdded, reducer.StageAddedPayload{
		OrderID: orderID,
		Stage:   stage,
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlParkReview parks an order's current stage for a human: the stage
// takes the review status, which holds the order's dispatch until advance,
// skip or requeue resolves it.
func (l *Loop) controlParkReview(orderID, reason string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("park-review requires order_id")
	}
	reason = strings.TrimSpace(reason)

	// Look up order to get stage info.
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	order, ok := legacyOrderView(l.canonical, orderID)
	if !ok {
		return fmt.Errorf("order %q not found", orderID)
	}

	// Determine stage info — use the active/most-recent stage.
	stageIdx, stage := activeStageForOrder(order)
	if stageIdx < 0 {
		// Fall back to last stage if none are active/pending.
		if len(order.Stages) > 0 {
			stageIdx = len(order.Stages) - 1
			stage = &order.Stages[stageIdx]
		} else {
			return fmt.Errorf("order %q has no stages", orderID)
		}
	}

	// Check if there's an active cook — use its session/worktree info.
	var sessionID, worktreeName, worktreePath string
	if cook, ok := l.cooks.activeCooksByOrder[orderID]; ok {
		sessionID = cook.session.ID()
		worktreeName = cook.worktreeName
		worktreePath = cook.worktreePath
	}

	if err := l.emitEventChecked(ingest.EventStageReviewParked, map[string]any{
		"order_id":      orderID,
		"stage_index":   stageIdx,
		"session_id":    sessionID,
		"worktree_name": worktreeName,
		"worktree_path": worktreePath,
		"reason":        reason,
		"task_key":      stage.TaskKey,
		"prompt":        stage.Prompt,
		"provider":      stage.Provider,
		"model":         stage.Model,
		"runtime":       stage.Runtime,
		"skill":         stage.Skill,
		"plan":          append([]string(nil), order.Plan...),
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// parkStageForReview parks the cook's stage for a human, as park-review
// does, when the cook's own stage message blocks advancing.
func (l *Loop) parkStageForReview(cook *cookHandle, reason string) error {
	if err := l.requireCanonicalOrder(cook.orderID); err != nil {
		return err
	}
	if err := l.emitEventChecked(ingest.EventStageReviewParked, reviewPayloadForCook(cook, reason)); err != nil {
		return err
	}
	return l.writeProjectionState()
}

func reviewPayloadForCook(cook *cookHandle, reason string) map[string]any {
	sessionID := ""
	if cook.session != nil {
		sessionID = cook.session.ID()
	}
	attemptID := ""
	if cook.attempt > 0 || cook.session != nil {
		attemptID = dispatchAttemptID(cook.orderID, cook.stageIndex, cook.attempt)
	}
	return map[string]any{
		"order_id":      cook.orderID,
		"stage_index":   cook.stageIndex,
		"attempt_id":    attemptID,
		"session_id":    sessionID,
		"worktree_name": cook.worktreeName,
		"worktree_path": cook.worktreePath,
		"reason":        reason,
		"task_key":      cook.stage.TaskKey,
		"prompt":        cook.stage.Prompt,
		"provider":      cook.stage.Provider,
		"model":         cook.stage.Model,
		"runtime":       cook.stage.Runtime,
		"skill":         cook.stage.Skill,
		"plan":          append([]string(nil), cook.plan...),
	}
}
