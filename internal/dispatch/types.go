package dispatch

import "github.com/angelocarasig/polaris/internal/state"

// DispatchPlan is the planner output for a single scheduling cycle.
type DispatchPlan struct {
	Candidates        []DispatchCandidate `json:"candidates"`
	Blocked           []BlockedCandidate  `json:"blocked"`
	CapacityRemaining int                 `json:"capacity_remaining"`
}

// DispatchCandidate is a stage ready for dispatch.
type DispatchCandidate struct {
	OrderID    string          `json:"order_id"`
	StageIndex int             `json:"stage_index"`
	Stage      state.StageNode `json:"stage"`
	Runtime    string          `json:"runtime"`
}

// BlockedCandidate is a stage that could not be dispatched.
type BlockedCandidate struct {
	OrderID    string `json:"order_id"`
	StageIndex int    `json:"stage_index"`
	Reason     string `json:"reason"`
}
