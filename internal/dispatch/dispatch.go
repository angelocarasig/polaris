package dispatch

import (
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/internal/rtcap"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
)

type blockedReason string

const (
	blockedReasonBusy      blockedReason = "busy"
	blockedReasonCapacity  blockedReason = "capacity"
	blockedReasonFailed    blockedReason = "failed"
	blockedReasonTicketed  blockedReason = "ticketed"
	blockedReasonNoPending blockedReason = "no pending stage"
	// blockedReasonSyncPending holds an order until its rebase onto a new
	// main head reports, so no stage runs in a worktree being rebased.
	blockedReasonSyncPending blockedReason = "sync_pending"
	// blockedReasonWriter holds a land or resolve stage, which rewrites the
	// order branch, while a writer agent works on it.
	blockedReasonWriter blockedReason = "order_branch_writer"
)

// PlanDispatches scans canonical state and returns dispatch candidates plus
// blocked reasons. blockedOrders are external blockers such as ticket
// ownership that should prevent dispatch before capacity is applied.
func PlanDispatches(s state.State, maxConcurrent int, blockedOrders map[string]string) DispatchPlan {
	if maxConcurrent < 0 {
		maxConcurrent = 0
	}

	busyIndex := s.OrderBusyIndex()
	capacity := maxConcurrent - len(busyIndex)
	if capacity < 0 {
		capacity = 0
	}

	plan := DispatchPlan{
		Candidates:        make([]DispatchCandidate, 0),
		Blocked:           make([]BlockedCandidate, 0),
		CapacityRemaining: capacity,
	}

	orderIDs := sortedOrderIDs(s.Orders)
	for _, orderID := range orderIDs {
		order := s.Orders[orderID]
		if order.Status.IsTerminal() && order.Status != state.OrderFailed {
			continue
		}

		stageIndex, stage, ok := firstPendingStage(order)
		if order.Status == state.OrderFailed {
			if !ok {
				stageIndex = firstBlockedStageIndex(order)
			}
			plan.Blocked = append(plan.Blocked, BlockedCandidate{
				OrderID:    orderID,
				StageIndex: stageIndex,
				Reason:     string(blockedReasonFailed),
			})
			continue
		}

		// Landing orders dispatch so their land stage can run. In-review
		// orders wait for an external decision and are skipped.
		switch order.Status {
		case state.OrderPending, state.OrderActive, state.OrderLanding:
		default:
			continue
		}
		if !ok {
			plan.Blocked = append(plan.Blocked, BlockedCandidate{
				OrderID:    orderID,
				StageIndex: -1,
				Reason:     string(blockedReasonNoPending),
			})
			continue
		}

		if order.Delivery != nil && order.Delivery.SyncPending {
			plan.Blocked = append(plan.Blocked, BlockedCandidate{
				OrderID:    orderID,
				StageIndex: stageIndex,
				Reason:     string(blockedReasonSyncPending),
			})
			continue
		}

		if stage.Kind.RewritesBranch() {
			if _, writing := order.OrderBranchWriter(); writing {
				plan.Blocked = append(plan.Blocked, BlockedCandidate{
					OrderID:    orderID,
					StageIndex: stageIndex,
					Reason:     string(blockedReasonWriter),
				})
				continue
			}
		}

		if blockedOrders != nil {
			if reason := strings.TrimSpace(blockedOrders[orderID]); reason != "" {
				plan.Blocked = append(plan.Blocked, BlockedCandidate{
					OrderID:    orderID,
					StageIndex: stageIndex,
					Reason:     reason,
				})
				continue
			}
		}

		if _, busy := busyIndex[orderID]; busy {
			plan.Blocked = append(plan.Blocked, BlockedCandidate{
				OrderID:    orderID,
				StageIndex: stageIndex,
				Reason:     string(blockedReasonBusy),
			})
			continue
		}

		if len(plan.Candidates) >= capacity {
			plan.Blocked = append(plan.Blocked, BlockedCandidate{
				OrderID:    orderID,
				StageIndex: stageIndex,
				Reason:     string(blockedReasonCapacity),
			})
			continue
		}

		plan.Candidates = append(plan.Candidates, DispatchCandidate{
			OrderID:    orderID,
			StageIndex: stageIndex,
			Stage:      stage,
			Runtime:    resolvedRuntimeName(stage.Runtime),
		})
	}

	plan.CapacityRemaining = capacity - len(plan.Candidates)
	if plan.CapacityRemaining < 0 {
		plan.CapacityRemaining = 0
	}
	return plan
}

func sortedOrderIDs(orders map[string]state.OrderNode) []string {
	nodes := make([]state.OrderNode, 0, len(orders))
	for _, order := range orders {
		nodes = append(nodes, order)
	}
	slices.SortFunc(nodes, func(a, b state.OrderNode) int {
		if a.Sequence == b.Sequence {
			return strings.Compare(a.OrderID, b.OrderID)
		}
		if a.Sequence < b.Sequence {
			return -1
		}
		return 1
	})
	ids := make([]string, 0, len(nodes))
	for _, order := range nodes {
		ids = append(ids, order.OrderID)
	}
	return ids
}

func firstPendingStage(order state.OrderNode) (int, state.StageNode, bool) {
	for i := range order.Stages {
		if isPendingStage(order.Stages[i].Status) {
			return i, order.Stages[i], true
		}
	}
	return -1, state.StageNode{}, false
}

func firstBlockedStageIndex(order state.OrderNode) int {
	for i := range order.Stages {
		if !order.Stages[i].Status.IsTerminal() {
			return order.Stages[i].StageIndex
		}
	}
	if len(order.Stages) == 0 {
		return -1
	}
	return order.Stages[0].StageIndex
}

func isPendingStage(status state.StageLifecycleStatus) bool {
	return status == "" || status == state.StagePending
}

func resolvedRuntimeName(raw string) string {
	name := stringx.Normalize(raw)
	if name == "" {
		return rtcap.ProcessCaps.Name
	}
	return name
}
