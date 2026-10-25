package reducer

import (
	"reflect"
	"testing"
	"time"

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
			if current.Orders["schedule"].Title != "old" {
				t.Fatal("reducer mutated its input state")
			}
		})
	}
}

// TestOrderCreatedKeepsATerminalOrdersDeliveryWork never wipes the branch
// and PR of a terminal order the scheduler proposes again:
//   - failed: requeued in place, as order_requeued does, on its branch and
//     PR, with the proposal's stages as its next run. Its delivery, agents,
//     queue position and creation time are kept.
//   - completed: its PR merged, so the create is refused and nothing
//     changes; the loop refuses the proposal before it gets here.
//   - cancelled: its branch is queued for deletion and its PR closed, so
//     nothing open is lost, and it is replaced as before.
func TestOrderCreatedKeepsATerminalOrdersDeliveryWork(t *testing.T) {
	created := fixtureTime()
	delivery := &state.OrderDeliveryNode{
		Branch: "polaris/ALE-10", BaseSHA: "base", HeadSHA: "head", PRNumber: 7, ReviewRound: 2,
		Tracker: state.TrackerRef{Provider: "linear", ID: "uuid-10", Key: "ALE-10"},
	}
	existing := func(status state.OrderLifecycleStatus) state.State {
		return state.State{Orders: map[string]state.OrderNode{"ALE-10": {
			OrderID: "ALE-10", Sequence: 4, Title: "old", Status: status, CreatedAt: created,
			Stages:   []state.StageNode{stageNode(0, "execute", "", state.StageFailed)},
			Delivery: delivery,
			Driver:   &state.DriverNode{SessionID: "d0", Status: state.AgentFailed},
			Agents:   []state.AgentNode{{ID: "student-1", Status: state.AgentDone}},
		}}}
	}
	event := mustStateEvent(90, ingest.EventOrderCreated, map[string]any{
		"order_id": "ALE-10", "title": "new",
		"stages":      []map[string]any{stageDef("drive", "")},
		"tracker_ref": map[string]any{"provider": "linear", "id": "uuid-10", "key": "ALE-10"},
	}, created.Add(time.Hour))

	t.Run("failed", func(t *testing.T) {
		next, _, err := Reduce(existing(state.OrderFailed), event)
		if err != nil {
			t.Fatal(err)
		}
		order := next.Orders["ALE-10"]
		if order.Status != state.OrderPending || order.Title != "new" {
			t.Fatalf("order = %+v, want it requeued, pending, titled new", order)
		}
		if got, want := stageKeys(order.Stages), []string{"drive:pending"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("stages = %v, want the proposal's %v", got, want)
		}
		if !reflect.DeepEqual(order.Delivery, delivery) {
			t.Fatalf("delivery = %+v, want it kept: %+v", order.Delivery, delivery)
		}
		if order.Sequence != 4 || !order.CreatedAt.Equal(created) || len(order.Agents) != 1 || order.Driver == nil {
			t.Fatalf("order = %+v, want its sequence, creation time, agents and driver kept", order)
		}
	})
	t.Run("completed", func(t *testing.T) {
		current := existing(state.OrderCompleted)
		next, _, err := Reduce(current, event)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(next.Orders["ALE-10"], current.Orders["ALE-10"]) {
			t.Fatalf("completed order = %+v, want it unchanged", next.Orders["ALE-10"])
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		next, _, err := Reduce(existing(state.OrderCancelled), event)
		if err != nil {
			t.Fatal(err)
		}
		order := next.Orders["ALE-10"]
		if order.Status != state.OrderPending || order.Delivery == nil || order.Delivery.Branch != "" || order.Delivery.Tracker.Key != "ALE-10" {
			t.Fatalf("order = %+v, want it replaced fresh, keeping only its tracker link", order)
		}
	})
}

// TestOrderCreatedOnAFailedOrderFollowsItsPR acts on the PR state the loop
// read from GitHub: merged leaves the failed order as it is (the loop
// refuses the proposal first); closed replaces it fresh, as a cancelled
// one is; open requeues it in place, taking the proposal's tracker link
// when it had none. A failed order with only a PR requeues on it too.
func TestOrderCreatedOnAFailedOrderFollowsItsPR(t *testing.T) {
	failed := func(branch string, pr int, tracker state.TrackerRef) state.State {
		return state.State{Orders: map[string]state.OrderNode{"ALE-10": {
			OrderID: "ALE-10", Sequence: 4, Title: "old", Status: state.OrderFailed,
			Stages:   []state.StageNode{stageNode(0, "execute", "", state.StageFailed)},
			Delivery: &state.OrderDeliveryNode{Branch: branch, PRNumber: pr, Tracker: tracker},
		}}}
	}
	ref := state.TrackerRef{Provider: "linear", ID: "uuid-10", Key: "ALE-10"}
	create := func(current state.State, prState string) state.OrderNode {
		t.Helper()
		next, _, err := Reduce(current, mustStateEvent(91, ingest.EventOrderCreated, map[string]any{
			"order_id": "ALE-10", "title": "new", "pr_state": prState,
			"stages":      []map[string]any{stageDef("drive", "")},
			"tracker_ref": map[string]any{"provider": ref.Provider, "id": ref.ID, "key": ref.Key},
		}, fixtureTime()))
		if err != nil {
			t.Fatal(err)
		}
		return next.Orders["ALE-10"]
	}

	merged := failed("polaris/ALE-10", 7, ref)
	if got := create(merged, PRStateMerged); !reflect.DeepEqual(got, merged.Orders["ALE-10"]) {
		t.Fatalf("merged PR: order = %+v, want it unchanged", got)
	}
	if got := create(failed("polaris/ALE-10", 7, ref), PRStateClosed); got.Status != state.OrderPending || !reflect.DeepEqual(got.Delivery, &state.OrderDeliveryNode{Tracker: ref}) {
		t.Fatalf("closed PR: order = %+v, want it fresh, keeping only the tracker link", got)
	}
	got := create(failed("polaris/ALE-10", 7, state.TrackerRef{}), PRStateOpen)
	if got.Status != state.OrderPending || got.Delivery.PRNumber != 7 || got.Delivery.Branch != "polaris/ALE-10" || got.Delivery.Tracker != ref {
		t.Fatalf("open PR, no tracker link: order = %+v, want it requeued on PR #7 with the proposal's tracker link", got)
	}
	got = create(failed("", 5, ref), "")
	if got.Status != state.OrderPending || got.Delivery.PRNumber != 5 || got.Title != "new" {
		t.Fatalf("PR-only order = %+v, want it requeued on PR #5 with the proposal", got)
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
