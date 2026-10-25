package loop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
)

// RegistryDiff captures what changed between two registry snapshots.
type RegistryDiff struct {
	Added   []string
	Removed []string
}

// diffRegistryKeys compares old and new registry key sets.
func diffRegistryKeys(old, new taskreg.Registry) RegistryDiff {
	oldKeys := make(map[string]struct{})
	for _, tt := range old.All() {
		oldKeys[tt.Key] = struct{}{}
	}
	newKeys := make(map[string]struct{})
	for _, tt := range new.All() {
		newKeys[tt.Key] = struct{}{}
	}

	var added []string
	for k := range newKeys {
		if _, ok := oldKeys[k]; !ok {
			added = append(added, k)
		}
	}
	var removed []string
	for k := range oldKeys {
		if _, ok := newKeys[k]; !ok {
			removed = append(removed, k)
		}
	}
	return RegistryDiff{Added: added, Removed: removed}
}

// auditOrders checks the orders against the registry once it is rebuilt,
// for orders whose skills were removed from the library. Only an order's
// pending, never-started stages need a skill again, so an order with none
// left (in review, landing, every stage done) is never touched, and
// neither is one with a stage running: its next stage is judged when it is
// dispatched. An order none of whose pending stages resolve:
//   - is dropped when it never started and has no branch or PR, as nothing
//     is lost with it;
//   - otherwise fails, naming the missing skills in the loop's events, its
//     log and the loop's log. Its delivery (branch, PR, tracker link) is
//     kept and its tracker issue is not moved, so the user can restore the
//     skills and requeue it.
func (l *Loop) auditOrders() {
	if err := l.ensureCanonicalLoaded(); err != nil {
		l.logger.Warn("order audit: read orders failed", "error", err)
		return
	}
	var dropped []string
	var failed []OrderFailedPayload
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		missing, ok := l.unrunnablePendingStages(order)
		if !ok {
			continue
		}
		if !orderStarted(order) && !order.HasDeliveryWork() {
			if err := l.emitOrderEvent(ingest.EventOrderRemoved, reducer.OrderRemovedPayload{
				OrderID: order.OrderID,
				Reason:  "no stages resolve",
			}); err != nil {
				l.logger.Warn("order audit: remove order failed", "order", order.OrderID, "error", err)
				return
			}
			dropped = append(dropped, order.OrderID)
			l.logger.Warn("dropped order: no stages resolve", "order", order.OrderID, "missing_skills", missing)
			continue
		}
		reason := missingSkillsReason(order, missing)
		if err := l.emitOrderEvent(ingest.EventOrderFailed, map[string]any{"order_id": order.OrderID}); err != nil {
			l.logger.Warn("order audit: fail order failed", "order", order.OrderID, "error", err)
			return
		}
		failed = append(failed, OrderFailedPayload{OrderID: order.OrderID, Reason: reason})
		l.logger.Warn("order failed: its next stages' skills were removed", "order", order.OrderID, "missing_skills", missing, "reason", reason)
		line := fmt.Sprintf("- %s polaris: failed: %s\n", l.deps.Now().UTC().Format(time.RFC3339), reason)
		if err := appendFile(agentwatch.LogPath(l.runtimeDir, order.OrderID), line); err != nil {
			l.logger.Warn("append to order log failed", "order", order.OrderID, "error", err)
		}
	}
	if len(dropped) == 0 && len(failed) == 0 {
		return
	}
	if err := l.writeProjectionState(); err != nil {
		l.logger.Warn("order audit: write orders failed", "error", err)
		return
	}
	for _, id := range dropped {
		_ = l.events.Emit(LoopEventOrderDropped, OrderDroppedPayload{OrderID: id, Reason: "no stages resolve"})
	}
	for _, payload := range failed {
		_ = l.events.Emit(LoopEventOrderFailed, payload)
	}
}

// unrunnablePendingStages reports whether order is stuck on removed
// skills: it is pending or active, runs no stage, and has pending,
// never-started stages none of which resolve. missing names their skills,
// sorted.
func (l *Loop) unrunnablePendingStages(order state.OrderNode) (missing []string, stuck bool) {
	if order.Status != state.OrderPending && order.Status != state.OrderActive {
		return nil, false
	}
	pending := 0
	for _, stage := range order.Stages {
		if stage.Status != state.StagePending {
			if !stage.Status.IsTerminal() {
				return nil, false
			}
			continue
		}
		if len(stage.Attempts) > 0 {
			continue
		}
		pending++
		if strings.EqualFold(order.OrderID, scheduleOrderID) && strings.EqualFold(strings.TrimSpace(stage.TaskKey), scheduleOrderID) {
			return nil, false
		}
		if _, ok := l.registry.ResolveStage(taskreg.StageInput{TaskKey: stage.TaskKey, Skill: stage.Skill}); ok {
			return nil, false
		}
		name := strings.TrimSpace(stage.Skill)
		if name == "" {
			name = strings.TrimSpace(stage.TaskKey)
		}
		if !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing, pending > 0
}

// orderStarted reports whether any stage of order ran or is past pending.
func orderStarted(order state.OrderNode) bool {
	for _, stage := range order.Stages {
		if stage.Status != state.StagePending || len(stage.Attempts) > 0 {
			return true
		}
	}
	return false
}

// missingSkillsReason says why the audit failed order and what is kept.
func missingSkillsReason(order state.OrderNode, missing []string) string {
	reason := fmt.Sprintf("the skills of its next stages were removed from the library (%s), so it cannot go on", strings.Join(missing, ", "))
	var kept []string
	if d := order.Delivery; d != nil {
		if d.Branch != "" {
			kept = append(kept, "branch "+d.Branch)
		}
		if d.PRNumber > 0 {
			kept = append(kept, fmt.Sprintf("PR #%d", d.PRNumber))
		}
		if d.Tracker.Key != "" {
			kept = append(kept, "issue "+d.Tracker.Key)
		}
	}
	if len(kept) > 0 {
		reason += "; its " + strings.Join(kept, ", ") + " are kept as they are"
	}
	return reason + ": restore the skills and requeue the order, or cancel it"
}
