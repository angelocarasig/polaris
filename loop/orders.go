package loop

import (
	"errors"
	"fmt"
	"os"
	"reflect"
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

// activeStageForOrder returns the index and pointer to the currently active or
// first pending stage. Returns (-1, nil) if no stage is active/pending.
func activeStageForOrder(order Order) (int, *Stage) {
	for i := range order.Stages {
		switch order.Stages[i].Status {
		case StageStatusActive, StageStatusPending:
			return i, &order.Stages[i]
		}
	}
	return -1, nil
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
	// Promoted reports that orders-next.json existed and was valid. With
	// no Orders it scheduled nothing, whether the scheduler proposed none
	// or every one was dropped or refused, and the scheduler cools down.
	Promoted bool
	// Unresolved are the incoming stages no skill runs, dropped from the
	// orders promoted.
	Unresolved []orderx.UnresolvedStage
	// Refused say why proposed orders were not promoted (refusedProposal).
	Refused []string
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
	unresolved := orderx.UnresolvedStages(incoming, reg)

	normalized, _, err := NormalizeAndValidateOrders(incoming, reg, cfg)
	if err != nil {
		_ = os.Rename(nextPath, nextPath+".bad")
		return promotion{}, ordersValidationError{cause: err, archivedPath: nextPath + ".bad"}
	}
	normalized, _ = ApplyOrderRoutingDefaults(normalized, reg, cfg)

	orders := make([]IncomingOrder, 0, len(normalized.Orders))
	var refused []string
	for _, order := range normalized.Orders {
		if reason := refusedProposal(canonical, order.ID); reason != "" {
			refused = append(refused, reason)
			continue
		}
		orders = append(orders, IncomingOrder{
			Order:  order,
			Intent: incomingOrderIntent(canonical, order.ID),
		})
	}
	return promotion{
		Orders:     orders,
		Promoted:   true,
		Unresolved: unresolved,
		Refused:    refused,
	}, nil
}

// refusedProposal says why a proposed order may not be promoted, or ""
// when it may: its ID is a completed order with a branch or PR, which
// merged, so new work cannot run on it. A failed one is requeued on its
// branch and PR instead (order_created does), and a cancelled one has
// nothing open to lose.
func refusedProposal(canonical state.State, orderID string) string {
	existing, ok := canonical.Orders[orderID]
	if !ok || existing.Status != state.OrderCompleted || !existing.HasDeliveryWork() {
		return ""
	}
	what := "branch " + existing.Delivery.Branch
	if existing.Delivery.PRNumber > 0 {
		what = fmt.Sprintf("PR #%d", existing.Delivery.PRNumber)
	}
	return fmt.Sprintf("order %s is already completed, its %s merged: new work on it needs an order with a new ID, so it was not scheduled", orderID, what)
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
