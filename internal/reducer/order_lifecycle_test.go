package reducer

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func stageDef(taskKey, prompt string) map[string]any {
	return map[string]any{
		"task_key": taskKey,
		"prompt":   prompt,
		"provider": "claude",
		"model":    "claude-opus-5-5",
		"runtime":  "process",
	}
}

func stageNode(index int, taskKey, prompt string, status state.StageLifecycleStatus) state.StageNode {
	return state.StageNode{
		StageIndex: index,
		TaskKey:    taskKey,
		Prompt:     prompt,
		Provider:   "claude",
		Model:      "claude-opus-5-5",
		Runtime:    "process",
		Status:     status,
	}
}

func stageKeys(stages []state.StageNode) []string {
	keys := make([]string, 0, len(stages))
	for _, stage := range stages {
		keys = append(keys, stage.TaskKey+":"+string(stage.Status))
	}
	return keys
}

func TestOrderCreatedAddsPendingOrder(t *testing.T) {
	ts := fixtureTime()
	current := state.State{Orders: map[string]state.OrderNode{
		"a": {OrderID: "a", Sequence: 0, Status: state.OrderActive},
		"b": {OrderID: "b", Sequence: 4, Status: state.OrderCompleted},
	}}

	event := mustStateEvent(70, ingest.EventOrderCreated, map[string]any{
		"order_id":  " new ",
		"title":     " ship it ",
		"plan":      []string{"plans/1.md"},
		"rationale": "because",
		"stages":    []map[string]any{stageDef("execute", "go"), stageDef("quality", "")},
	}, ts)

	next, effects, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 {
		t.Fatalf("order_created should emit no effects, got %d", len(effects))
	}
	order, ok := next.Orders["new"]
	if !ok {
		t.Fatalf("order not created: %+v", next.Orders)
	}
	if order.Status != state.OrderPending {
		t.Fatalf("status = %q, want pending", order.Status)
	}
	if order.Title != "ship it" || order.Rationale != "because" || !reflect.DeepEqual(order.Plan, []string{"plans/1.md"}) {
		t.Fatalf("metadata = %q / %q / %v", order.Title, order.Rationale, order.Plan)
	}
	if order.Sequence != 5 {
		t.Fatalf("sequence = %d, want 5 (after the highest existing sequence)", order.Sequence)
	}
	if got, want := stageKeys(order.Stages), []string{"execute:pending", "quality:pending"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %v, want %v", got, want)
	}
	if order.Stages[1].StageIndex != 1 {
		t.Fatalf("stage index = %d, want 1", order.Stages[1].StageIndex)
	}
	if !order.CreatedAt.Equal(ts) || next.LastEventID != "70" {
		t.Fatalf("created_at = %v, last_event_id = %q", order.CreatedAt, next.LastEventID)
	}
}

func TestOrderCreatedReplacesTerminalOrder(t *testing.T) {
	for _, status := range []state.OrderLifecycleStatus{state.OrderFailed, state.OrderCompleted, state.OrderCancelled} {
		t.Run(string(status), func(t *testing.T) {
			ts := fixtureTime()
			current := state.State{
				Orders: map[string]state.OrderNode{
					"schedule": {
						OrderID:  "schedule",
						Sequence: 3,
						Title:    "old",
						Status:   status,
						Stages:   []state.StageNode{stageNode(0, "schedule", "", state.StageFailed)},
					},
				},
				PendingReviews: map[string]state.PendingReviewNode{"schedule": {OrderID: "schedule"}},
			}

			event := mustStateEvent(71, ingest.EventOrderCreated, map[string]any{
				"order_id": "schedule",
				"title":    "new",
				"stages":   []map[string]any{stageDef("schedule", "")},
			}, ts)

			next, _, err := Reduce(current, event)
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			order := next.Orders["schedule"]
			if order.Status != state.OrderPending || order.Title != "new" {
				t.Fatalf("order = %+v, want fresh pending order titled new", order)
			}
			if order.Sequence != 3 {
				t.Fatalf("sequence = %d, want 3 (replacement keeps queue position)", order.Sequence)
			}
			if got, want := stageKeys(order.Stages), []string{"schedule:pending"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("stages = %v, want %v", got, want)
			}
			if _, ok := next.PendingReviews["schedule"]; ok {
				t.Fatal("replacing a terminal order must drop its stale pending review")
			}
			if current.Orders["schedule"].Title != "old" {
				t.Fatal("reducer mutated its input state")
			}
		})
	}
}

func TestOrderCreatedDuplicateLiveOrderIsNoop(t *testing.T) {
	for _, status := range []state.OrderLifecycleStatus{state.OrderPending, state.OrderActive} {
		t.Run(string(status), func(t *testing.T) {
			current := state.State{Orders: map[string]state.OrderNode{
				"dup": {
					OrderID: "dup",
					Title:   "existing",
					Status:  status,
					Stages:  []state.StageNode{stageNode(0, "execute", "", state.StageRunning)},
				},
			}}
			event := mustStateEvent(72, ingest.EventOrderCreated, map[string]any{
				"order_id": "dup",
				"title":    "replacement",
				"stages":   []map[string]any{stageDef("reflect", "")},
			}, fixtureTime())

			next, effects, err := Reduce(current, event)
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if !reflect.DeepEqual(next, current) || len(effects) != 0 {
				t.Fatal("duplicate order_created for a live order changed state")
			}
		})
	}
}

func TestOrderCreatedEmptyOrderIDIsNoop(t *testing.T) {
	current := state.State{}
	event := mustStateEvent(73, ingest.EventOrderCreated, map[string]any{"order_id": "  "}, fixtureTime())
	next, _, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if !reflect.DeepEqual(next, current) {
		t.Fatal("order_created without an order id changed state")
	}
}

func TestOrderAmendedKeepsCompletedPrefixAndCurrentStage(t *testing.T) {
	ts := fixtureTime()
	running := stageNode(1, "execute", "ship this", state.StageRunning)
	running.Attempts = []state.AttemptNode{{AttemptID: "a-1", SessionID: "s-1", Status: state.AttemptRunning}}
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {
			OrderID: "o",
			Title:   "existing",
			Status:  state.OrderActive,
			Stages: []state.StageNode{
				stageNode(0, "plan", "", state.StageCompleted),
				running,
				stageNode(2, "quality", "", state.StagePending),
				stageNode(3, "reflect", "", state.StagePending),
			},
		},
	}}

	event := mustStateEvent(74, ingest.EventOrderAmended, map[string]any{
		"order_id": "o",
		"title":    "amended",
		"stages": []map[string]any{
			stageDef("plan", ""),
			stageDef("execute", "ship this"),
			stageDef("adversarial-review", ""),
		},
	}, ts)

	next, effects, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 {
		t.Fatalf("order_amended should emit no effects, got %d", len(effects))
	}
	order := next.Orders["o"]
	want := []string{"plan:completed", "execute:running", "adversarial-review:pending"}
	if got := stageKeys(order.Stages); !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %v, want %v", got, want)
	}
	for i, stage := range order.Stages {
		if stage.StageIndex != i {
			t.Fatalf("stage %d index = %d", i, stage.StageIndex)
		}
	}
	if len(order.Stages[1].Attempts) != 1 || order.Stages[1].Attempts[0].SessionID != "s-1" {
		t.Fatalf("current stage attempts = %+v, want the running attempt kept", order.Stages[1].Attempts)
	}
	if order.Status != state.OrderActive || order.Title != "amended" || !order.UpdatedAt.Equal(ts) {
		t.Fatalf("order = %+v", order)
	}
	if next.LastEventID != "74" {
		t.Fatalf("last_event_id = %q, want 74", next.LastEventID)
	}
}

func TestOrderAmendedReplacesChangedCurrentStage(t *testing.T) {
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {
			OrderID: "o",
			Status:  state.OrderPending,
			Stages: []state.StageNode{
				stageNode(0, "execute", "old prompt", state.StageRunning),
				stageNode(1, "quality", "", state.StagePending),
			},
		},
	}}
	event := mustStateEvent(75, ingest.EventOrderAmended, map[string]any{
		"order_id": "o",
		"stages":   []map[string]any{stageDef("execute", "new prompt"), stageDef("adversarial-review", "")},
	}, fixtureTime())

	next, _, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	order := next.Orders["o"]
	want := []string{"execute:pending", "adversarial-review:pending"}
	if got := stageKeys(order.Stages); !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %v, want %v", got, want)
	}
	if order.Stages[0].Prompt != "new prompt" {
		t.Fatalf("stage 0 prompt = %q, want new prompt", order.Stages[0].Prompt)
	}
}

func TestOrderAmendedIdenticalProposalIsNoop(t *testing.T) {
	current := state.State{Orders: map[string]state.OrderNode{
		"o": {
			OrderID: "o",
			Title:   "same",
			Status:  state.OrderActive,
			Stages:  []state.StageNode{stageNode(0, "execute", "go", state.StagePending)},
		},
	}}
	event := mustStateEvent(76, ingest.EventOrderAmended, map[string]any{
		"order_id": "o",
		"title":    "same",
		"stages":   []map[string]any{stageDef("execute", "go")},
	}, fixtureTime())

	next, _, err := Reduce(current, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if !reflect.DeepEqual(next, current) {
		t.Fatal("re-applying an identical amendment changed state")
	}
}

func TestOrderAmendedRefusedUnlessPendingOrActive(t *testing.T) {
	statuses := []state.OrderLifecycleStatus{
		state.OrderFailed,
		state.OrderCompleted,
		state.OrderCancelled,
		// A status this reducer doesn't know yet, such as a later delivery
		// status, must be protected too.
		state.OrderLifecycleStatus("in_review"),
	}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			current := state.State{Orders: map[string]state.OrderNode{
				"o": {
					OrderID: "o",
					Status:  status,
					Stages:  []state.StageNode{stageNode(0, "execute", "", state.StagePending)},
				},
			}}
			event := mustStateEvent(77, ingest.EventOrderAmended, map[string]any{
				"order_id": "o",
				"stages":   []map[string]any{stageDef("reflect", "")},
			}, fixtureTime())

			next, _, err := Reduce(current, event)
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if !reflect.DeepEqual(next, current) {
				t.Fatalf("order_amended changed an order with status %q", status)
			}
		})
	}
}

func TestOrderAmendedMissingOrderOrNoCurrentStageIsNoop(t *testing.T) {
	current := state.State{Orders: map[string]state.OrderNode{
		"done": {
			OrderID: "done",
			Status:  state.OrderActive,
			Stages:  []state.StageNode{stageNode(0, "execute", "", state.StageCompleted)},
		},
	}}
	for _, orderID := range []string{"missing", "done"} {
		event := mustStateEvent(78, ingest.EventOrderAmended, map[string]any{
			"order_id": orderID,
			"stages":   []map[string]any{stageDef("reflect", "")},
		}, fixtureTime())
		next, _, err := Reduce(current, event)
		if err != nil {
			t.Fatalf("reduce %s: %v", orderID, err)
		}
		if !reflect.DeepEqual(next, current) {
			t.Fatalf("order_amended for %q changed state", orderID)
		}
	}
}
