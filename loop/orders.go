package loop

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
)

func activeTicketTargetSet(brief mise.Brief) map[string]struct{} {
	targets := make(map[string]struct{}, len(brief.Tickets))
	for _, ticket := range brief.Tickets {
		target := strings.TrimSpace(ticket.Target)
		if target == "" {
			continue
		}
		switch ticket.Status {
		case "active", "blocked":
			targets[target] = struct{}{}
		}
	}
	return targets
}

// dispatchCandidate is a lightweight struct identifying a stage ready for dispatch.
type dispatchCandidate struct {
	OrderID    string
	StageIndex int
	Stage      Stage
}

// activeOrderIDs returns active order IDs that still have pending work.
func activeOrderIDs(orders OrdersFile) []string {
	ids := make([]string, 0, len(orders.Orders))
	for _, order := range orders.Orders {
		if order.Status != OrderStatusActive {
			continue
		}
		for _, stage := range order.Stages {
			if stage.Status == StageStatusActive || stage.Status == StageStatusMerging || stage.Status == StageStatusPending {
				ids = append(ids, order.ID)
				break
			}
		}
	}
	return ids
}

// busyTargets returns order IDs currently blocked by an active stage.
func busyTargets(orders OrdersFile) map[string]bool {
	busy := make(map[string]bool)
	for _, order := range orders.Orders {
		if order.Status != OrderStatusActive {
			continue
		}
		for _, stage := range order.Stages {
			if stage.Status == StageStatusActive || stage.Status == StageStatusMerging {
				busy[order.ID] = true
				break
			}
			if stage.Status == StageStatusPending {
				break
			}
		}
	}
	return busy
}

// activeStageForOrder returns the index and pointer to the currently active or
// first pending stage. Returns (-1, nil) if no stage is active/pending.
func activeStageForOrder(order Order) (int, *Stage) {
	for i := range order.Stages {
		switch order.Stages[i].Status {
		case StageStatusActive, StageStatusMerging, StageStatusPending:
			return i, &order.Stages[i]
		}
	}
	return -1, nil
}

// advanceOrder marks the current active/first-pending stage as completed.
// If all stages complete, removes the order and returns removed=true.
func advanceOrder(orders OrdersFile, orderID string) (OrdersFile, bool, error) {
	idx := -1
	for i := range orders.Orders {
		if orders.Orders[i].ID == orderID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return orders, false, fmt.Errorf("order %q not found", orderID)
	}

	orders = cloneOrdersFile(orders)
	order := &orders.Orders[idx]

	// Find and complete the current active/first-pending stage.
	advanced := false
	for i := range order.Stages {
		switch order.Stages[i].Status {
		case StageStatusActive, StageStatusMerging, StageStatusPending:
			order.Stages[i].Status = StageStatusCompleted
			advanced = true
		}
		if advanced {
			break
		}
	}
	if !advanced {
		return orders, false, fmt.Errorf("order %q has no active or pending stage to advance", orderID)
	}

	// Check if all stages are completed.
	allDone := true
	for _, s := range order.Stages {
		if s.Status != StageStatusCompleted {
			allDone = false
			break
		}
	}

	if allDone {
		orders.Orders = slices.Delete(orders.Orders, idx, idx+1)
		return orders, true, nil
	}

	return orders, false, nil
}

// failStage marks the current active/pending stage as failed and marks the
// order as failed for explicit recovery via control commands.
func failStage(orders OrdersFile, orderID string, reason string) (OrdersFile, error) {
	idx := -1
	for i := range orders.Orders {
		if orders.Orders[i].ID == orderID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return orders, fmt.Errorf("order %q not found", orderID)
	}

	orders = cloneOrdersFile(orders)
	order := &orders.Orders[idx]

	// Mark current active/pending stage as failed.
	for i := range order.Stages {
		s := &order.Stages[i]
		if s.Status == StageStatusActive || s.Status == StageStatusMerging || s.Status == StageStatusPending {
			s.Status = StageStatusFailed
			break
		}
	}
	order.Status = OrderStatusFailed
	return orders, nil
}

// cancelOrder marks all non-completed stages as cancelled and removes the order.
func cancelOrder(orders OrdersFile, orderID string) (OrdersFile, error) {
	idx := -1
	for i := range orders.Orders {
		if orders.Orders[i].ID == orderID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return orders, fmt.Errorf("order %q not found", orderID)
	}

	orders = cloneOrdersFile(orders)
	order := &orders.Orders[idx]

	for i := range order.Stages {
		if order.Stages[i].Status != StageStatusCompleted {
			order.Stages[i].Status = StageStatusCancelled
		}
	}

	orders.Orders = slices.Delete(orders.Orders, idx, idx+1)
	return orders, nil
}

// dispatchableStages finds the first pending stage per order that is ready for dispatch.
// Orders in busy/adopted/ticketed sets are skipped.
func dispatchableStages(orders OrdersFile, busy, adopted, ticketed map[string]struct{}) []dispatchCandidate {
	var candidates []dispatchCandidate

	for _, order := range orders.Orders {
		if order.Status != OrderStatusActive {
			continue
		}

		// Skip orders in busy/adopted/ticketed sets.
		if _, ok := busy[order.ID]; ok {
			continue
		}
		if _, ok := adopted[order.ID]; ok {
			continue
		}
		if _, ok := ticketed[order.ID]; ok {
			continue
		}

		// Skip degenerate orders with empty stages.
		if len(order.Stages) == 0 {
			continue
		}

		// Find first pending stage; skip if current stage is active (already dispatched).
		for i, s := range order.Stages {
			if s.Status == StageStatusActive || s.Status == StageStatusMerging {
				// Already dispatched — order is busy at stage level.
				break
			}
			if s.Status == StageStatusPending {
				candidates = append(candidates, dispatchCandidate{
					OrderID:    order.ID,
					StageIndex: i,
					Stage:      s,
				})
				break
			}
		}
	}

	return candidates
}

// cloneOrdersFile returns a shallow copy of the OrdersFile with a new Orders slice.
func cloneOrdersFile(of OrdersFile) OrdersFile {
	newOrders := make([]Order, len(of.Orders))
	for i, o := range of.Orders {
		newOrders[i] = cloneOrder(o)
	}
	of.Orders = newOrders
	return of
}

// cloneOrder returns a copy of an Order with new stage slices.
func cloneOrder(o Order) Order {
	o.Stages = slices.Clone(o.Stages)
	if o.Plan != nil {
		o.Plan = slices.Clone(o.Plan)
	}
	return o
}

func readOrders(path string) (OrdersFile, error) {
	return orderx.ReadOrders(path)
}

func writeOrdersAtomic(path string, of OrdersFile) error {
	return orderx.WriteOrdersAtomic(path, of)
}

type ordersNextRejectedError struct {
	cause error
}

func (e ordersNextRejectedError) Error() string {
	if e.cause == nil {
		return "orders-next rejected"
	}
	return e.cause.Error()
}

func (e ordersNextRejectedError) Unwrap() error {
	return e.cause
}

func isOrdersNextRejectedError(err error) bool {
	var target ordersNextRejectedError
	return errors.As(err, &target)
}

// ordersValidationError reports scheduler orders that parsed but failed
// validation. The loop asks the scheduler to repair them.
type ordersValidationError struct {
	cause        error
	archivedPath string
}

func (e ordersValidationError) Error() string {
	if e.cause == nil {
		return "orders validation failed"
	}
	return e.cause.Error()
}

func (e ordersValidationError) Unwrap() error {
	return e.cause
}

// OrderIntent says how an incoming scheduler order applies to canonical state.
type OrderIntent string

const (
	// OrderIntentCreated creates a new order, or replaces a terminal one.
	OrderIntentCreated OrderIntent = "created"
	// OrderIntentAmended amends a live order's not-yet-started stages.
	OrderIntentAmended OrderIntent = "amended"
)

// IncomingOrder is a normalized scheduler order plus how it applies to
// canonical state.
type IncomingOrder struct {
	Order  Order
	Intent OrderIntent
}

// promotion is the parsed content of orders-next.json.
type promotion struct {
	Orders []IncomingOrder
	// Promoted reports that orders-next.json existed and was valid.
	Promoted bool
	// EmptyPromotion reports that the scheduler proposed no orders at all.
	EmptyPromotion bool
}

// consumeOrdersNext reads orders-next.json, normalizes and validates the
// incoming orders against the registry and config, and classifies each one
// against canonical state. It does not change any state: the caller turns the
// result into order_created / order_amended events and removes
// orders-next.json once they are applied. Re-reading the same file after a
// crash is idempotent, because a duplicate create of a live order is a no-op
// and re-applying an amendment converges.
//
// An unparseable or invalid file is renamed to .bad so it doesn't block
// future cycles, and an ordersNextRejectedError is returned.
func consumeOrdersNext(nextPath string, canonical state.State, reg taskreg.Registry, cfg config.Config) (promotion, error) {
	nextData, err := os.ReadFile(nextPath)
	if os.IsNotExist(err) {
		return promotion{}, nil
	}
	if err != nil {
		return promotion{}, fmt.Errorf("read orders-next: %w", err)
	}

	reject := func(err error) (promotion, error) {
		// Preserve the file for debugging rather than deleting it.
		_ = os.Rename(nextPath, nextPath+".bad")
		cause := fmt.Errorf("invalid orders-next.json (renamed to .bad): %w", err)
		return promotion{}, ordersNextRejectedError{cause: cause}
	}

	compact, err := orderx.ParseCompactOrders(nextData)
	if err != nil {
		return reject(err)
	}
	incoming, err := orderx.ExpandCompactOrders(compact)
	if err != nil {
		return reject(err)
	}
	emptyPromotion := len(incoming.Orders) == 0

	normalized, _, err := NormalizeAndValidateOrders(incoming, reg, cfg)
	if err != nil {
		_ = os.Rename(nextPath, nextPath+".bad")
		return promotion{}, ordersValidationError{cause: err, archivedPath: nextPath + ".bad"}
	}
	normalized, _ = ApplyOrderRoutingDefaults(normalized, reg, cfg)

	orders := make([]IncomingOrder, 0, len(normalized.Orders))
	for _, order := range normalized.Orders {
		orders = append(orders, IncomingOrder{
			Order:  order,
			Intent: incomingOrderIntent(canonical, order.ID),
		})
	}
	return promotion{
		Orders:         orders,
		Promoted:       true,
		EmptyPromotion: emptyPromotion,
	}, nil
}

// incomingOrderIntent creates orders that are unknown or terminal and amends
// the rest. The reducer refuses amendments to orders that aren't pending or
// active.
func incomingOrderIntent(canonical state.State, orderID string) OrderIntent {
	existing, ok := canonical.Orders[orderID]
	if !ok || existing.Status.IsTerminal() {
		return OrderIntentCreated
	}
	return OrderIntentAmended
}

func sameStageDefinition(a Stage, b Stage) bool {
	a.Status = ""
	b.Status = ""
	return reflect.DeepEqual(a, b)
}

// NormalizeAndValidateOrders delegates to orderx.
func NormalizeAndValidateOrders(of OrdersFile, reg taskreg.Registry, cfg config.Config) (OrdersFile, bool, error) {
	return orderx.NormalizeAndValidateOrders(of, reg, cfg)
}

// ApplyOrderRoutingDefaults delegates to orderx.
func ApplyOrderRoutingDefaults(of OrdersFile, reg taskreg.Registry, cfg config.Config) (OrdersFile, bool) {
	return orderx.ApplyOrderRoutingDefaults(of, reg, cfg)
}
