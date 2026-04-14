package loop

import (
	"fmt"
	"os"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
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

// auditOrders checks each order's stages against the current registry.
// Orders with no resolvable stages are removed with order_removed events.
// Emits order.dropped events.
func (l *Loop) auditOrders() {
	orders, err := l.currentOrders()
	if err != nil {
		fmt.Fprintf(os.Stderr, "order-audit: read orders: %v\n", err)
		return
	}
	var droppedIDs []string
	for _, order := range orders.Orders {
		if l.orderHasResolvableStage(order) {
			continue
		}
		if err := l.emitOrderEvent(ingest.EventOrderRemoved, reducer.OrderRemovedPayload{
			OrderID: order.ID,
			Reason:  "no stages resolve",
		}); err != nil {
			fmt.Fprintf(os.Stderr, "order-audit: remove order %q: %v\n", order.ID, err)
			return
		}
		droppedIDs = append(droppedIDs, order.ID)
		fmt.Fprintf(os.Stderr, "dropped order %q: no stages resolve\n", order.ID)
	}
	if len(droppedIDs) == 0 {
		return
	}
	if err := l.writeProjectionState(); err != nil {
		fmt.Fprintf(os.Stderr, "order-audit: write orders: %v\n", err)
		return
	}

	for _, id := range droppedIDs {
		_ = l.events.Emit(LoopEventOrderDropped, OrderDroppedPayload{
			OrderID: id,
			Reason:  "no stages resolve",
		})
	}
}

func (l *Loop) orderHasResolvableStage(order Order) bool {
	for _, stage := range order.Stages {
		if isScheduleOrder(order) && isScheduleStage(stage) {
			return true
		}
		if _, ok := l.registry.ResolveStage(taskreg.StageInput{
			TaskKey: stage.TaskKey,
			Skill:   stage.Skill,
		}); ok {
			return true
		}
	}
	return false
}
