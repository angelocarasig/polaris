package dispatch

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/state"
)

func TestPlanDispatches(t *testing.T) {
	runningAttempt := state.AttemptNode{AttemptID: "att-running", Status: state.AttemptRunning}

	tests := []struct {
		name          string
		input         state.State
		maxConcurrent int
		blockedOrders map[string]string
		wantCand      []DispatchCandidate
		wantBlocked   []BlockedCandidate
		wantRemaining int
	}{
		{
			name: "picks first pending stage per order",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
							{StageIndex: 1, Status: state.StagePending, Runtime: ""},
							{StageIndex: 2, Status: state.StagePending, Runtime: "cursor"},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending, Runtime: "sprites"},
						},
					},
					"order-c": {
						OrderID: "order-c",
						Status:  state.OrderCompleted,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 5,
			wantCand: []DispatchCandidate{
				{OrderID: "order-a", StageIndex: 1, Runtime: "process"},
				{OrderID: "order-b", StageIndex: 0, Runtime: "sprites"},
			},
			wantBlocked:   []BlockedCandidate{},
			wantRemaining: 3,
		},
		{
			name: "holds orders owing a rebase, landing included",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID:  "order-a",
						Status:   state.OrderActive,
						Stages:   []state.StageNode{{StageIndex: 0, Status: state.StagePending}},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/a", SyncPending: true},
					},
					"order-b": {
						OrderID:  "order-b",
						Status:   state.OrderLanding,
						Stages:   []state.StageNode{{StageIndex: 0, Status: state.StagePending}},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/b", SyncPending: true},
					},
					"order-c": {
						OrderID:  "order-c",
						Status:   state.OrderActive,
						Stages:   []state.StageNode{{StageIndex: 0, Status: state.StagePending}},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/c"},
					},
				},
			},
			maxConcurrent: 5,
			wantCand: []DispatchCandidate{
				{OrderID: "order-c", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 0, Reason: "sync_pending"},
				{OrderID: "order-b", StageIndex: 0, Reason: "sync_pending"},
			},
			wantRemaining: 4,
		},
		{
			name: "skips busy orders with active stages",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageRunning, Attempts: []state.AttemptNode{runningAttempt}},
							{StageIndex: 1, Status: state.StagePending},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 3,
			wantCand: []DispatchCandidate{
				{OrderID: "order-b", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 1, Reason: "busy"},
			},
			wantRemaining: 1,
		},
		{
			name: "blocks failed orders from canonical status",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderFailed,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 2,
			wantCand: []DispatchCandidate{
				{OrderID: "order-b", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 0, Reason: "failed"},
			},
			wantRemaining: 1,
		},
		{
			name: "respects capacity limit",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-c": {
						OrderID: "order-c",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-z": {
						OrderID: "order-z",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageRunning, Attempts: []state.AttemptNode{runningAttempt}},
							{StageIndex: 1, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 2,
			wantCand: []DispatchCandidate{
				{OrderID: "order-a", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-b", StageIndex: 0, Reason: "capacity"},
				{OrderID: "order-c", StageIndex: 0, Reason: "capacity"},
				{OrderID: "order-z", StageIndex: 1, Reason: "busy"},
			},
			wantRemaining: 0,
		},
		{
			name: "returns blocked candidates with reasons",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageRunning, Attempts: []state.AttemptNode{runningAttempt}},
							{StageIndex: 1, Status: state.StagePending},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-c": {
						OrderID: "order-c",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
						},
					},
					"order-d": {
						OrderID: "order-d",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-e": {
						OrderID: "order-e",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 2,
			blockedOrders: map[string]string{"order-b": string(blockedReasonTicketed)},
			wantCand: []DispatchCandidate{
				{OrderID: "order-d", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 1, Reason: "busy"},
				{OrderID: "order-b", StageIndex: 0, Reason: "ticketed"},
				{OrderID: "order-c", StageIndex: -1, Reason: "no pending stage"},
				{OrderID: "order-e", StageIndex: 0, Reason: "capacity"},
			},
			wantRemaining: 0,
		},
		{
			name: "applies external blocked reasons before capacity",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 1,
			blockedOrders: map[string]string{"order-a": string(blockedReasonTicketed)},
			wantCand: []DispatchCandidate{
				{OrderID: "order-b", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 0, Reason: "ticketed"},
			},
			wantRemaining: 0,
		},
		{
			name: "landing order dispatches its pending land stage",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderLanding,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
							{StageIndex: 1, Status: state.StagePending, Kind: state.StageKindLand, TaskKey: "land"},
						},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-a"},
					},
				},
			},
			maxConcurrent: 1,
			wantCand: []DispatchCandidate{
				{OrderID: "order-a", StageIndex: 1, Runtime: "process"},
			},
			wantBlocked:   []BlockedCandidate{},
			wantRemaining: 0,
		},
		{
			name: "land and resolve wait for a live writer on the order branch",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderLanding,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
							{StageIndex: 1, Status: state.StagePending, Kind: state.StageKindLand, TaskKey: "land"},
						},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-a"},
						Agents:   []state.AgentNode{{ID: "student-1", Role: "student", Status: state.AgentRunning, Branch: "polaris/order-a"}},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderPending,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
							{StageIndex: 1, Status: state.StagePending, Kind: state.StageKindResolve, TaskKey: "resolve"},
						},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-b"},
						Agents:   []state.AgentNode{{ID: "pilot-1", Role: "pilot", Status: state.AgentQueued, Branch: "polaris/order-b"}},
					},
					// A read-only agent, or a writer on a sub-branch, holds nothing.
					"order-c": {
						OrderID: "order-c",
						Status:  state.OrderLanding,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending, Kind: state.StageKindLand, TaskKey: "land"},
						},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-c"},
						Agents: []state.AgentNode{
							{ID: "reviewer-1", Role: "reviewer", Status: state.AgentRunning, Branch: "polaris/order-c"},
							{ID: "student-1", Role: "student", Status: state.AgentRunning, Branch: "polaris/order-c--student-1"},
						},
					},
				},
			},
			maxConcurrent: 3,
			wantCand: []DispatchCandidate{
				{OrderID: "order-c", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked: []BlockedCandidate{
				{OrderID: "order-a", StageIndex: 1, Reason: "order_branch_writer"},
				{OrderID: "order-b", StageIndex: 1, Reason: "order_branch_writer"},
			},
			wantRemaining: 2,
		},
		{
			name: "in_review order is skipped and does not use capacity",
			input: state.State{
				Orders: map[string]state.OrderNode{
					"order-a": {
						OrderID: "order-a",
						Status:  state.OrderInReview,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StageCompleted},
						},
						Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-a", PRNumber: 7},
					},
					"order-b": {
						OrderID: "order-b",
						Status:  state.OrderActive,
						Stages: []state.StageNode{
							{StageIndex: 0, Status: state.StagePending},
						},
					},
				},
			},
			maxConcurrent: 1,
			wantCand: []DispatchCandidate{
				{OrderID: "order-b", StageIndex: 0, Runtime: "process"},
			},
			wantBlocked:   []BlockedCandidate{},
			wantRemaining: 0,
		},
		{
			name:          "empty state returns empty plan",
			input:         state.State{},
			maxConcurrent: 3,
			wantCand:      []DispatchCandidate{},
			wantBlocked:   []BlockedCandidate{},
			wantRemaining: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PlanDispatches(tt.input, tt.maxConcurrent, tt.blockedOrders)
			assertCandidates(t, got.Candidates, tt.wantCand)
			if !reflect.DeepEqual(got.Blocked, tt.wantBlocked) {
				t.Fatalf("blocked mismatch:\n got=%+v\nwant=%+v", got.Blocked, tt.wantBlocked)
			}
			if got.CapacityRemaining != tt.wantRemaining {
				t.Fatalf("capacity remaining mismatch: got %d want %d", got.CapacityRemaining, tt.wantRemaining)
			}
		})
	}
}

func TestPlanDispatchesEdgeCases(t *testing.T) {
	t.Run("empty stages and multi-stage order", func(t *testing.T) {
		s := state.State{
			Orders: map[string]state.OrderNode{
				"empty": {
					OrderID: "empty",
					Status:  state.OrderActive,
					Stages:  []state.StageNode{},
				},
				"grouped": {
					OrderID: "grouped",
					Status:  state.OrderActive,
					Stages: []state.StageNode{
						{StageIndex: 0, Status: state.StageCompleted},
						{StageIndex: 1, Status: state.StagePending},
						{StageIndex: 2, Status: state.StagePending},
					},
				},
			},
		}

		plan := PlanDispatches(s, 2, nil)
		assertCandidates(t, plan.Candidates, []DispatchCandidate{
			{OrderID: "grouped", StageIndex: 1, Runtime: "process"},
		})
		if len(plan.Blocked) != 1 || plan.Blocked[0].OrderID != "empty" || plan.Blocked[0].Reason != "no pending stage" {
			t.Fatalf("unexpected blocked entries: %+v", plan.Blocked)
		}
	})
}

func assertCandidates(t *testing.T, got, want []DispatchCandidate) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("candidate count mismatch: got %d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].OrderID != want[i].OrderID {
			t.Fatalf("candidate[%d] order mismatch: got %q want %q", i, got[i].OrderID, want[i].OrderID)
		}
		if got[i].StageIndex != want[i].StageIndex {
			t.Fatalf("candidate[%d] stage index mismatch: got %d want %d", i, got[i].StageIndex, want[i].StageIndex)
		}
		if got[i].Runtime != want[i].Runtime {
			t.Fatalf("candidate[%d] runtime mismatch: got %q want %q", i, got[i].Runtime, want[i].Runtime)
		}
	}
}
