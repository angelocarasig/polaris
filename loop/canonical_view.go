package loop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
)

// This file is the one adapter from canonical state to the legacy Order and
// Stage shapes the cook pipeline still carries (cook handles, prompts,
// scheduler helpers). It only reads canonical state: nothing here writes
// back, and nothing outside this file converts canonical nodes to legacy
// orders.

// legacyOrdersView returns the live orders of s in the legacy shape, in
// scheduling order. Completed and cancelled orders are left out, matching
// what orders.json shows.
func legacyOrdersView(s state.State) OrdersFile {
	nodes := make([]state.OrderNode, 0, len(s.Orders))
	for _, node := range s.Orders {
		if projection.LegacyOrderHidden(node.Status) {
			continue
		}
		nodes = append(nodes, node)
	}
	slices.SortStableFunc(nodes, func(a, b state.OrderNode) int {
		if c := cmp.Compare(a.Sequence, b.Sequence); c != 0 {
			return c
		}
		return cmp.Compare(a.OrderID, b.OrderID)
	})
	orders := make([]Order, 0, len(nodes))
	for _, node := range nodes {
		orders = append(orders, legacyOrderFromNode(node))
	}
	return OrdersFile{
		Orders:       orders,
		ActionNeeded: append([]string(nil), s.ActionNeeded...),
	}
}

// legacyOrderView returns the canonical order with the given ID in the legacy
// shape. It reports false when the order is missing, completed or cancelled.
func legacyOrderView(s state.State, orderID string) (Order, bool) {
	node, ok := s.Orders[strings.TrimSpace(orderID)]
	if !ok || projection.LegacyOrderHidden(node.Status) {
		return Order{}, false
	}
	return legacyOrderFromNode(node), true
}

func legacyOrderFromNode(node state.OrderNode) Order {
	stages := make([]Stage, 0, len(node.Stages))
	for _, stage := range node.Stages {
		stages = append(stages, legacyStageFromNode(stage))
	}
	return Order{
		ID:        node.OrderID,
		Title:     node.Title,
		Plan:      append([]string(nil), node.Plan...),
		Rationale: node.Rationale,
		Stages:    stages,
		Status:    projection.LegacyOrderStatus(node.Status),
	}
}

func legacyStageFromNode(node state.StageNode) Stage {
	return Stage{
		TaskKey:     node.TaskKey,
		Prompt:      node.Prompt,
		Skill:       node.Skill,
		Provider:    node.Provider,
		Model:       node.Model,
		Runtime:     node.Runtime,
		Status:      projection.LegacyStageStatus(node.Status),
		Extra:       cloneLegacyExtra(node.Extra),
		ExtraPrompt: node.ExtraPrompt,
	}
}
