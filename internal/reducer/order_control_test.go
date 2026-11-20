package reducer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func controlTestState() state.State {
	return state.State{
		Orders: map[string]state.OrderNode{
			"a": {OrderID: "a", Sequence: 0, Status: state.OrderActive, Title: "alpha", Stages: []state.StageNode{
				stageNode(0, "execute", "build", state.StageCompleted),
				stageNode(1, "quality", "check", state.StagePending),
				stageNode(2, "reflect", "", state.StagePending),
			}},
			"b": {OrderID: "b", Sequence: 1, Status: state.OrderFailed, Stages: []state.StageNode{
				withAttempt(stageNode(0, "execute", "fix", state.StageFailed), "b-0-execute"),
				stageNode(1, "quality", "", state.StagePending),
			}},
			"c": {OrderID: "c", Sequence: 2, Status: state.OrderActive, Stages: []state.StageNode{
				withAttempt(stageNode(0, "execute", "run", state.StageRunning), "c-0-execute"),
			}},
			"r": {OrderID: "r", Sequence: 3, Status: state.OrderInReview, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageCompleted),
			}},
			"done": {OrderID: "done", Sequence: 4, Status: state.OrderCompleted, Stages: []state.StageNode{
				stageNode(0, "execute", "", state.StageCompleted),
			}},
		},
		LastEventID: "10",
	}
}

func withAttempt(stage state.StageNode, worktreeName string) state.StageNode {
	stage.Attempts = []state.AttemptNode{{AttemptID: "att-" + worktreeName, WorktreeName: worktreeName}}
	return stage
}

func sequences(s state.State) map[string]int {
	out := make(map[string]int, len(s.Orders))
	for id, order := range s.Orders {
		out[id] = order.Sequence
	}
	return out
}

// TestOrderControlEvents applies each control event once, checks the result,
// then applies it again and checks nothing changes.
func TestOrderControlEvents(t *testing.T) {
	tests := []struct {
		name        string
		eventType   ingest.EventType
		payload     map[string]any
		noop        bool
		wantEffects []EffectType
		check       func(t *testing.T, next state.State)
	}{
		{
			name:      "order_edited changes the first pending stage",
			eventType: ingest.EventOrderEdited,
			payload: map[string]any{
				"order_id": "a", "stage_index": 1, "title": "beta",
				"prompt": "recheck", "provider": "codex", "model": "gpt-5.4", "skill": "quality", "task_key": "review",
			},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["a"]
				stage := order.Stages[1]
				if order.Title != "beta" || stage.Prompt != "recheck" || stage.Provider != "codex" ||
					stage.Model != "gpt-5.4" || stage.Skill != "quality" || stage.TaskKey != "review" {
					t.Fatalf("edited order = %+v", order)
				}
				if order.Stages[2].TaskKey != "reflect" || order.Stages[0].Prompt != "build" {
					t.Fatalf("other stages changed: %+v", order.Stages)
				}
			},
		},
		{
			name:      "order_edited keeps empty fields",
			eventType: ingest.EventOrderEdited,
			payload:   map[string]any{"order_id": "a", "stage_index": 1, "model": "gpt-5.4"},
			check: func(t *testing.T, next state.State) {
				stage := next.Orders["a"].Stages[1]
				if stage.Model != "gpt-5.4" || stage.Prompt != "check" || stage.Provider != "claude" {
					t.Fatalf("stage = %+v", stage)
				}
			},
		},
		{
			name:      "order_edited ignores a stage that is not the first pending one",
			eventType: ingest.EventOrderEdited,
			payload:   map[string]any{"order_id": "a", "stage_index": 2, "prompt": "late"},
			noop:      true,
		},
		{
			name:      "order_edited ignores an order whose current stage is running",
			eventType: ingest.EventOrderEdited,
			payload:   map[string]any{"order_id": "c", "stage_index": 0, "prompt": "late"},
			noop:      true,
		},
		{
			name:      "order_edited ignores an order in review",
			eventType: ingest.EventOrderEdited,
			payload:   map[string]any{"order_id": "r", "stage_index": 0, "prompt": "late"},
			noop:      true,
		},
		{
			name:        "order_cancelled cancels open stages and emits cleanup",
			eventType:   ingest.EventOrderCancelled,
			payload:     map[string]any{"order_id": "c", "reason": "skipped"},
			wantEffects: []EffectType{EffectCleanup},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["c"]
				if order.Status != state.OrderCancelled || order.Stages[0].Status != state.StageCancelled {
					t.Fatalf("order = %+v", order)
				}
			},
		},
		{
			name:        "order_cancelled keeps completed stages",
			eventType:   ingest.EventOrderCancelled,
			payload:     map[string]any{"order_id": "a", "reason": "skipped"},
			wantEffects: []EffectType{EffectCleanup},
			check: func(t *testing.T, next state.State) {
				if got, want := stageKeys(next.Orders["a"].Stages), []string{"execute:completed", "quality:cancelled", "reflect:cancelled"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("stages = %v, want %v", got, want)
				}
			},
		},
		{
			name:        "order_cancelled cancels a failed order",
			eventType:   ingest.EventOrderCancelled,
			payload:     map[string]any{"order_id": "b", "reason": "skipped"},
			wantEffects: []EffectType{EffectCleanup},
			check: func(t *testing.T, next state.State) {
				if got := next.Orders["b"].Status; got != state.OrderCancelled {
					t.Fatalf("status = %q, want cancelled", got)
				}
			},
		},
		{
			name:      "order_cancelled ignores a completed order",
			eventType: ingest.EventOrderCancelled,
			payload:   map[string]any{"order_id": "done", "reason": "skipped"},
			noop:      true,
		},
		{
			name:      "order_requeued resets failed stages",
			eventType: ingest.EventOrderRequeued,
			payload:   map[string]any{"order_id": "b"},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["b"]
				if order.Status != state.OrderPending {
					t.Fatalf("status = %q, want pending", order.Status)
				}
				if got, want := stageKeys(order.Stages), []string{"execute:pending", "quality:pending"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("stages = %v, want %v", got, want)
				}
				if len(order.Stages[0].Attempts) != 1 {
					t.Fatal("requeue should keep attempt history")
				}
			},
		},
		{
			name:      "order_requeued ignores an order with nothing to requeue",
			eventType: ingest.EventOrderRequeued,
			payload:   map[string]any{"order_id": "a"},
			noop:      true,
		},
		{
			name:      "order_requeued ignores an unknown order",
			eventType: ingest.EventOrderRequeued,
			payload:   map[string]any{"order_id": "missing"},
			noop:      true,
		},
		{
			name:      "orders_reordered sets sequences",
			eventType: ingest.EventOrdersReordered,
			payload:   map[string]any{"order_ids": []string{"c", "a", "missing", "b"}},
			check: func(t *testing.T, next state.State) {
				want := map[string]int{"c": 0, "a": 1, "b": 2, "r": 3, "done": 4}
				if got := sequences(next); !reflect.DeepEqual(got, want) {
					t.Fatalf("sequences = %v, want %v", got, want)
				}
			},
		},
		{
			name:      "orders_reordered ignores the current order",
			eventType: ingest.EventOrdersReordered,
			payload:   map[string]any{"order_ids": []string{"a", "b", "c"}},
			noop:      true,
		},
		{
			name:      "stage_added inserts after the last completed stage",
			eventType: ingest.EventStageAdded,
			payload: map[string]any{"order_id": "a", "stage": map[string]any{
				"task_key": "docs", "prompt": "write", "status": "completed",
			}},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["a"]
				if got, want := stageKeys(order.Stages), []string{"execute:completed", "docs:pending", "quality:pending", "reflect:pending"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("stages = %v, want %v", got, want)
				}
				for i, stage := range order.Stages {
					if stage.StageIndex != i {
						t.Fatalf("stage %d index = %d", i, stage.StageIndex)
					}
				}
			},
		},
		{
			name:      "stage_added reopens a failed order",
			eventType: ingest.EventStageAdded,
			payload:   map[string]any{"order_id": "b", "stage": map[string]any{"task_key": "oops"}},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["b"]
				if order.Status != state.OrderPending {
					t.Fatalf("status = %q, want pending", order.Status)
				}
				if got, want := stageKeys(order.Stages), []string{"execute:failed", "oops:pending", "quality:pending"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("stages = %v, want %v", got, want)
				}
			},
		},
		{
			name:      "stage_added goes after a running stage",
			eventType: ingest.EventStageAdded,
			payload:   map[string]any{"order_id": "c", "stage": map[string]any{"task_key": "review"}},
			check: func(t *testing.T, next state.State) {
				order := next.Orders["c"]
				if got, want := stageKeys(order.Stages), []string{"execute:running", "review:pending"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("stages = %v, want %v", got, want)
				}
				if got := order.Stages[0].Attempts; len(got) != 1 || got[0].AttemptID != "att-c-0-execute" {
					t.Fatalf("running stage attempts = %+v, want its attempt kept at index 0", got)
				}
			},
		},
		{
			name:      "stage_added ignores an order in review",
			eventType: ingest.EventStageAdded,
			payload:   map[string]any{"order_id": "r", "stage": map[string]any{"task_key": "oops"}},
			noop:      true,
		},
		{
			name:      "order_removed deletes the order",
			eventType: ingest.EventOrderRemoved,
			payload:   map[string]any{"order_id": "c", "reason": "done"},
			check: func(t *testing.T, next state.State) {
				if _, ok := next.Orders["c"]; ok {
					t.Fatal("order c should be removed")
				}
			},
		},
		{
			name:      "order_removed ignores an unknown order",
			eventType: ingest.EventOrderRemoved,
			payload:   map[string]any{"order_id": "missing"},
			noop:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current := controlTestState()
			event := mustStateEvent(11, tt.eventType, tt.payload, fixtureTime())

			next, effects, err := Reduce(current, event)
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if tt.noop {
				if !reflect.DeepEqual(next, controlTestState()) {
					t.Fatalf("expected no change, got %+v", next.Orders)
				}
				if len(effects) != 0 {
					t.Fatalf("expected no effects, got %d", len(effects))
				}
				return
			}
			assertEffectTypes(t, effects, tt.wantEffects...)
			if next.LastEventID != "11" {
				t.Fatalf("last event id = %q, want 11", next.LastEventID)
			}
			if reflect.DeepEqual(current, next) {
				t.Fatal("expected state to change")
			}
			if !reflect.DeepEqual(current, controlTestState()) {
				t.Fatal("reduce mutated its input state")
			}
			tt.check(t, next)

			again, effects, err := Reduce(next, event)
			if err != nil {
				t.Fatalf("reduce again: %v", err)
			}
			if len(effects) != 0 {
				t.Fatalf("second apply emitted %d effects", len(effects))
			}
			if !reflect.DeepEqual(again, next) {
				t.Fatalf("second apply changed state:\n got %+v\nwant %+v", again.Orders, next.Orders)
			}
		})
	}
}

func TestOrderCancelledCleanupNamesLatestWorktree(t *testing.T) {
	event := mustStateEvent(11, ingest.EventOrderCancelled, map[string]any{"order_id": "c", "reason": "skipped"}, fixtureTime())
	_, effects, err := Reduce(controlTestState(), event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects, EffectCleanup)
	if payload := string(effects[0].Payload); !strings.Contains(payload, `"worktree_name":"c-0-execute"`) {
		t.Fatalf("cleanup payload = %s", payload)
	}
}

// The old per-stage review events are gone: an event log that still holds
// one replays as unknown and changes nothing.
func TestRetiredStageReviewEventsAreIgnored(t *testing.T) {
	current := controlTestState()
	for i, eventType := range []ingest.EventType{"stage_review_approved", "stage_review_changes_requested", "stage_review_rejected"} {
		event := mustStateEvent(ingest.EventID(11+i), eventType, map[string]any{"order_id": "c", "stage_index": 0}, fixtureTime())
		next, effects, err := Reduce(current, event)
		if err != nil || len(effects) != 0 || !reflect.DeepEqual(next, current) {
			t.Fatalf("%s: effects %d, err %v, changed %v", eventType, len(effects), err, !reflect.DeepEqual(next, current))
		}
	}
}

func TestEditableStageIndex(t *testing.T) {
	s := controlTestState()
	for id, want := range map[string]int{"a": 1, "b": 1, "c": -1, "r": -1, "done": -1} {
		if got := EditableStageIndex(s.Orders[id]); got != want {
			t.Errorf("EditableStageIndex(%s) = %d, want %d", id, got, want)
		}
	}
}

func TestRequeueRejectsCancelledDeliveryOrder(t *testing.T) {
	current := deliveryState(state.OrderCancelled, 7)
	next, effects, err := Reduce(current, mustStateEvent(11, ingest.EventOrderRequeued,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 || !reflect.DeepEqual(next, current) {
		t.Fatalf("requeue of a cancelled delivery order changed state: %q", next.Orders[deliveryOrderID].Status)
	}
}

// TestRequeueFollowsTheFailedOrdersPR acts on the PR state the loop read
// from GitHub before requeueing: a merged PR leaves the order as it is (the
// loop refuses first); a closed one makes the requeue fresh, as for a
// cancelled order: every stage pending again and only the tracker link
// kept, so the next run opens a new PR. A failed order with only a PR
// requeues in place on it.
func TestRequeueFollowsTheFailedOrdersPR(t *testing.T) {
	requeue := func(current state.State, prState string) state.State {
		t.Helper()
		next, _, err := Reduce(current, mustStateEvent(11, ingest.EventOrderRequeued,
			map[string]any{"order_id": deliveryOrderID, "pr_state": prState}, fixtureTime()))
		if err != nil {
			t.Fatalf("reduce: %v", err)
		}
		return next
	}
	failed := func() state.State {
		s := deliveryState(state.OrderFailed, 7)
		order := s.Orders[deliveryOrderID]
		order.Stages = append([]state.StageNode{stageNode(0, "gather", "", state.StageCompleted)}, stageNode(1, "execute", "", state.StageFailed))
		order.Delivery.Tracker = state.TrackerRef{Provider: "linear", Key: "ALE-7"}
		s.Orders[deliveryOrderID] = order
		return s
	}

	current := failed()
	if next := requeue(current, PRStateMerged); !reflect.DeepEqual(next, current) {
		t.Fatalf("requeue on a merged PR changed state: %+v", next.Orders[deliveryOrderID])
	}

	order := requeue(failed(), PRStateClosed).Orders[deliveryOrderID]
	if order.Status != state.OrderPending {
		t.Fatalf("status = %q, want pending", order.Status)
	}
	for _, stage := range order.Stages {
		if stage.Status != state.StagePending {
			t.Fatalf("stages = %v, want every stage pending again", stageKeys(order.Stages))
		}
	}
	if want := (&state.OrderDeliveryNode{Tracker: state.TrackerRef{Provider: "linear", Key: "ALE-7"}}); !reflect.DeepEqual(order.Delivery, want) {
		t.Fatalf("delivery = %+v, want only the tracker link %+v", order.Delivery, want)
	}

	prOnly := deliveryState(state.OrderFailed, 5)
	prOnly.Orders[deliveryOrderID].Delivery.Branch = ""
	order = requeue(prOnly, PRStateOpen).Orders[deliveryOrderID]
	if order.Status != state.OrderPending || order.Delivery == nil || order.Delivery.PRNumber != 5 {
		t.Fatalf("PR-only order = %+v, want it requeued on PR #5", order)
	}
}

// scheduledDeliveryOrder is a delivery order in review round 0 with the
// stages the scheduler gave it, all done: a drive stage, or an execute
// stage then a test-proof stage.
func scheduledDeliveryOrder(drive bool, tracker string) state.OrderNode {
	done := func(index int, taskKey string, kind state.StageKind) state.StageNode {
		stage := stageNode(index, taskKey, "", state.StageCompleted)
		stage.Kind = kind
		stage.Attempts = []state.AttemptNode{{AttemptID: taskKey + "-a0", SessionID: "s0", Status: state.AttemptCompleted}}
		return stage
	}
	stages := []state.StageNode{done(0, "execute", state.StageKindWork), done(1, "test-proof", state.StageKindProof)}
	if drive {
		stages = []state.StageNode{done(0, "drive", state.StageKindDrive)}
	}
	return state.OrderNode{
		OrderID: deliveryOrderID, Status: state.OrderInReview, Stages: stages,
		Delivery: &state.OrderDeliveryNode{Branch: "polaris/d1", PRNumber: 7, Tracker: state.TrackerRef{Key: tracker}},
	}
}

// failAt marks order's stages from the first unfinished one failed, then
// cancelled, and the order failed, as a stage failing ends it.
func failAt(order state.OrderNode) state.OrderNode {
	failed := false
	for i := range order.Stages {
		if order.Stages[i].Status.IsTerminal() {
			continue
		}
		order.Stages[i].Status = state.StageCancelled
		if !failed {
			order.Stages[i].Status = state.StageFailed
			failed = true
		}
	}
	order.Status = state.OrderFailed
	return order
}

// TestSynthesizersMarkTheirStages: every stage delivery adds (land,
// resolve, rework, proof clones, re-prove, drive re-prove) says it was
// synthesized, whatever review round it is in, and the scheduler's stages
// stay unmarked. The round cannot tell them apart: before the first
// rework every synthesized stage is in round 0.
func TestSynthesizersMarkTheirStages(t *testing.T) {
	for _, tt := range []struct {
		name  string
		drive bool
		run   func(state.OrderNode) []state.StageNode
	}{
		{"land", false, SynthesizeLand},
		{"resolve", false, SynthesizeResolve},
		{"resolve, drive order", true, SynthesizeResolve},
		{"rework", false, func(o state.OrderNode) []state.StageNode { return SynthesizeRework(o, "fix it") }},
		{"rework, drive order", true, func(o state.OrderNode) []state.StageNode { return SynthesizeRework(o, "fix it") }},
		{"reprove", false, SynthesizeReprove},
		{"drive reprove", true, func(o state.OrderNode) []state.StageNode { return SynthesizeDriveReprove(o, "main", "", "") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			order := scheduledDeliveryOrder(tt.drive, "ALE-7")
			out := tt.run(order)
			if len(out) <= len(order.Stages) {
				t.Fatalf("%s added no stage: %v", tt.name, stageKeys(out))
			}
			var scheduled []string
			for _, stage := range out {
				if !stage.Synthesized {
					scheduled = append(scheduled, stage.TaskKey)
				}
			}
			var want []string
			for _, stage := range order.Stages {
				want = append(want, stage.TaskKey)
			}
			if !reflect.DeepEqual(scheduled, want) {
				t.Fatalf("unmarked stages = %v, want only the scheduler's %v (all: %v)", scheduled, want, stageKeys(out))
			}
		})
	}
}

// TestFreshRequeueKeepsOnlyScheduledStages: a closed PR's requeue starts a
// fresh branch, so every stage delivery added for the closed PR goes and
// only the scheduler's stages stay, pending, with no attempts, numbered
// from 0. Two round-0 histories, where the review round cannot tell them
// apart: approved, a land conflict, then failed in resolve; and a
// re-prove after a rebase before review, failed. An order with no tracker
// link keeps no delivery, as a created one has none.
func TestFreshRequeueKeepsOnlyScheduledStages(t *testing.T) {
	landConflict := func(order state.OrderNode) state.OrderNode {
		order.Stages = SynthesizeLand(order)
		order.Stages[len(order.Stages)-1].Status = state.StageFailed
		order.Stages = SynthesizeResolve(order)
		return failAt(order)
	}
	reprove := func(order state.OrderNode) state.OrderNode {
		if order.Stages[0].Kind == state.StageKindDrive {
			order.Stages = SynthesizeDriveReprove(order, "main", "", "")
		} else {
			order.Stages = SynthesizeReprove(order)
		}
		return failAt(order)
	}
	for _, tt := range []struct {
		name    string
		drive   bool
		history func(state.OrderNode) state.OrderNode
		want    []string
	}{
		{"land conflict then resolve failed", false, landConflict, []string{"execute:pending", "test-proof:pending"}},
		{"land conflict then resolve failed, drive order", true, landConflict, []string{"drive:pending"}},
		{"round-0 reprove failed", false, reprove, []string{"execute:pending", "test-proof:pending"}},
		{"round-0 drive reprove failed", true, reprove, []string{"drive:pending"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			order := tt.history(scheduledDeliveryOrder(tt.drive, ""))
			if order.Delivery.ReviewRound != 0 || len(order.Stages) <= len(tt.want) {
				t.Fatalf("history = round %d, stages %v; want round 0 with stages added", order.Delivery.ReviewRound, stageKeys(order.Stages))
			}
			current := state.State{Orders: map[string]state.OrderNode{deliveryOrderID: order}}
			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventOrderRequeued,
				map[string]any{"order_id": deliveryOrderID, "pr_state": PRStateClosed}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			got := next.Orders[deliveryOrderID]
			if !reflect.DeepEqual(stageKeys(got.Stages), tt.want) {
				t.Fatalf("stages = %v (from %v), want only the scheduler's, pending: %v", stageKeys(got.Stages), stageKeys(order.Stages), tt.want)
			}
			for i, stage := range got.Stages {
				if stage.StageIndex != i || len(stage.Attempts) != 0 || stage.Synthesized {
					t.Fatalf("stage %d = %+v, want index %d, no attempts, scheduled", i, stage, i)
				}
			}
			if got.Status != state.OrderPending || got.Delivery != nil {
				t.Fatalf("order = %+v, want pending with no delivery (no tracker link)", got)
			}
		})
	}
}

// TestBranchChecksAgreeOnBlankBranches: a blank or whitespace branch name
// is no branch, for HasOrderBranch and HasDeliveryWork alike.
func TestBranchChecksAgreeOnBlankBranches(t *testing.T) {
	for branch, want := range map[string]bool{"": false, "  ": false, "polaris/d1": true} {
		order := state.OrderNode{Delivery: &state.OrderDeliveryNode{Branch: branch}}
		if got := HasOrderBranch(order); got != want {
			t.Errorf("HasOrderBranch(%q) = %v, want %v", branch, got, want)
		}
		if got := order.HasDeliveryWork(); got != want {
			t.Errorf("HasDeliveryWork(%q) = %v, want %v", branch, got, want)
		}
	}
}

func TestRequeueResumesFailedDeliveryOrderOnItsBranch(t *testing.T) {
	current := deliveryState(state.OrderFailed, 7)
	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventOrderRequeued,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	order := next.Orders[deliveryOrderID]
	if order.Status != state.OrderPending || order.Stages[0].Status != state.StagePending {
		t.Fatalf("order = %q, stage = %q; want both pending", order.Status, order.Stages[0].Status)
	}
	if !reflect.DeepEqual(order.Delivery, current.Orders[deliveryOrderID].Delivery) {
		t.Fatalf("delivery = %+v, want branch and PR kept", *order.Delivery)
	}
}
