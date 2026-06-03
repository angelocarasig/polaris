package reducer

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

var testTrackerRef = state.TrackerRef{Provider: "linear", ID: "uuid-d1", Key: "ENG-1", URL: "https://linear.app/x/issue/ENG-1"}

// tracked gives the delivery order in s a tracker issue.
func tracked(s state.State) state.State {
	order := s.Orders[deliveryOrderID]
	delivery := *order.Delivery
	delivery.Tracker = testTrackerRef
	order.Delivery = &delivery
	s.Orders[deliveryOrderID] = order
	return s
}

func isTrackerEffect(effectType EffectType) bool {
	switch effectType {
	case EffectTrackerTransition, EffectTrackerWorkpad, EffectTrackerLink:
		return true
	}
	return false
}

// TestTrackerEffectsPerTrigger checks which tracker effects each trigger
// plans, and that an order with no tracker ref plans none of them.
func TestTrackerEffectsPerTrigger(t *testing.T) {
	tests := []struct {
		name    string
		start   func() state.State
		event   ingest.EventType
		payload map[string]any
		want    []EffectType
		// to is the transition target, when want has a transition.
		to tracker.IssueState
	}{
		{
			name:    "first stage dispatch claims the issue",
			start:   func() state.State { return deliveryState(state.OrderPending, 0) },
			event:   ingest.EventDispatchRequested,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 0},
			want:    []EffectType{EffectDispatch, EffectTrackerTransition},
			to:      tracker.IssueInProgress,
		},
		{
			name:    "later stage dispatch claims nothing",
			start:   func() state.State { return deliveryState(state.OrderLanding, 7) },
			event:   ingest.EventDispatchRequested,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 1},
			want:    []EffectType{EffectDispatch},
		},
		{
			name:    "final stage with commits moves the issue to review",
			start:   func() state.State { return deliveryState(state.OrderActive, 0) },
			event:   ingest.EventStageCompleted,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "head_sha": "new-head"},
			// The issue moves to In Review from pr_published, not here.
			want: []EffectType{EffectTrackerWorkpad, EffectPublishPR},
		},
		{
			name:    "a published PR moves the issue to review",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventPRPublished,
			payload: map[string]any{"order_id": deliveryOrderID, "pr_number": 7},
			want:    []EffectType{EffectTrackerTransition},
			to:      tracker.IssueInReview,
		},
		{
			name:    "final stage without commits marks the issue done",
			start:   func() state.State { return deliveryState(state.OrderActive, 0) },
			event:   ingest.EventStageCompleted,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "head_sha": "base"},
			want:    []EffectType{EffectWriteProjection, EffectAck, EffectTrackerWorkpad, EffectTrackerTransition},
			to:      tracker.IssueDone,
		},
		{
			name:    "land stage completion updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderLanding, 7) },
			event:   ingest.EventStageCompleted,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 1},
			want:    []EffectType{EffectTrackerWorkpad},
		},
		{
			name:    "stage failure updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderActive, 0) },
			event:   ingest.EventStageFailed,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "error": "boom"},
			want:    []EffectType{EffectCleanup, EffectTrackerWorkpad},
		},
		{
			name:    "land conflict updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderLanding, 7) },
			event:   ingest.EventStageFailed,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "land_outcome": "conflict"},
			want:    []EffectType{EffectTrackerWorkpad},
		},
		{
			name:    "land failure returns the issue to review",
			start:   func() state.State { return deliveryState(state.OrderLanding, 7) },
			event:   ingest.EventStageFailed,
			payload: map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "land_outcome": "ci_failed"},
			want:    []EffectType{EffectTrackerWorkpad, EffectPublishPR},
		},
		{
			name:    "approval updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventReviewApprovedExternal,
			payload: map[string]any{"order_id": deliveryOrderID, "review_round": 0},
			want:    []EffectType{EffectTrackerWorkpad},
		},
		{
			name:    "rework updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventReviewReworkExternal,
			payload: map[string]any{"order_id": deliveryOrderID, "review_round": 0, "feedback_summary": "fix"},
			want:    []EffectType{EffectTrackerWorkpad},
		},
		{
			name:    "pr opened links the PR and updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderActive, 0) },
			event:   ingest.EventPROpened,
			payload: map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "pr_url": "https://github.com/o/r/pull/7"},
			want:    []EffectType{EffectTrackerLink, EffectTrackerWorkpad},
		},
		{
			name:    "external cancel only updates the workpad",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventIssueCancelledExternal,
			payload: map[string]any{"order_id": deliveryOrderID},
			want:    []EffectType{EffectTrackerWorkpad, EffectGitHubClosePR, EffectDeleteBranch},
		},
		{
			name:    "merge marks the issue done",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventPRMerged,
			payload: map[string]any{"order_id": deliveryOrderID, "pr_number": 7},
			want:    []EffectType{EffectTrackerTransition, EffectDeleteBranch},
			to:      tracker.IssueDone,
		},
		{
			name:    "close cancels the issue",
			start:   func() state.State { return deliveryState(state.OrderInReview, 7) },
			event:   ingest.EventPRClosed,
			payload: map[string]any{"order_id": deliveryOrderID, "pr_number": 7},
			want:    []EffectType{EffectTrackerTransition, EffectDeleteBranch},
			to:      tracker.IssueCancelled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := mustStateEvent(11, tt.event, tt.payload, fixtureTime())

			_, effects, err := Reduce(tracked(tt.start()), event)
			if err != nil {
				t.Fatalf("reduce with tracker ref: %v", err)
			}
			assertEffectTypes(t, effects, tt.want...)
			for i, effect := range effects {
				if wantID := effectIDForEvent(event.ID, i); effect.EffectID != wantID {
					t.Fatalf("effect %d id = %s, want %s", i, effect.EffectID, wantID)
				}
				if !isTrackerEffect(effect.Type) {
					continue
				}
				var payload TrackerTransitionPayload
				if err := json.Unmarshal(effect.Payload, &payload); err != nil {
					t.Fatalf("decode %s payload: %v", effect.Type, err)
				}
				if payload.OrderID != deliveryOrderID || payload.TrackerRef != testTrackerRef {
					t.Fatalf("%s payload = %s, want order %s and the tracker ref", effect.Type, effect.Payload, deliveryOrderID)
				}
				if effect.Type == EffectTrackerTransition && payload.To != tt.to {
					t.Fatalf("transition to = %q, want %q", payload.To, tt.to)
				}
			}

			_, untracked, err := Reduce(tt.start(), event)
			if err != nil {
				t.Fatalf("reduce without tracker ref: %v", err)
			}
			wantUntracked := slices.DeleteFunc(slices.Clone(tt.want), isTrackerEffect)
			assertEffectTypes(t, untracked, wantUntracked...)
		})
	}
}

func TestTrackerWorkpadPayloadSnapshotsOrder(t *testing.T) {
	start := tracked(deliveryState(state.OrderActive, 7))
	order := start.Orders[deliveryOrderID]
	order.Delivery.PRURL = "https://github.com/o/r/pull/7"
	order.Delivery.ReviewRound = 1
	order.Stages = append(order.Stages, state.StageNode{StageIndex: 1, TaskKey: "test-proof", Kind: state.StageKindProof, Status: state.StagePending})
	start.Orders[deliveryOrderID] = order

	_, effects, err := Reduce(start, mustStateEvent(11, ingest.EventStageFailed,
		map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "error": "tests failed"}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects, EffectCleanup, EffectTrackerWorkpad)
	var payload TrackerWorkpadPayload
	if err := json.Unmarshal(effects[1].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	want := delivery.Workpad{
		OrderID: deliveryOrderID,
		Round:   1,
		PRURL:   "https://github.com/o/r/pull/7",
		Stages: []delivery.WorkpadStage{
			{Name: "execute", Kind: "work", Status: "failed", Note: "tests failed"},
			{Name: "test-proof", Kind: "proof", Status: "pending"},
		},
	}
	if !reflect.DeepEqual(payload.Workpad, want) {
		t.Fatalf("workpad = %+v, want %+v", payload.Workpad, want)
	}
}

func TestTrackerLinkPayload(t *testing.T) {
	start := tracked(deliveryState(state.OrderActive, 0))
	order := start.Orders[deliveryOrderID]
	order.Title = "Add search"
	start.Orders[deliveryOrderID] = order

	_, effects, err := Reduce(start, mustStateEvent(11, ingest.EventPROpened,
		map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "pr_url": "https://github.com/o/r/pull/7"}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	var payload TrackerLinkPayload
	if err := json.Unmarshal(effects[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.URL != "https://github.com/o/r/pull/7" || payload.Title != "PR #7: Add search" {
		t.Fatalf("link payload = %+v", payload)
	}
}

// branchlessTracked returns a tracked order in status that never got a
// branch: its Delivery holds only the tracker ref.
func branchlessTracked(status state.OrderLifecycleStatus) state.State {
	s := deliveryState(status, 0)
	order := s.Orders[deliveryOrderID]
	order.Delivery = &state.OrderDeliveryNode{Tracker: testTrackerRef}
	s.Orders[deliveryOrderID] = order
	return s
}

func TestBranchlessTrackedOrderIsArchived(t *testing.T) {
	next, _, err := Reduce(branchlessTracked(state.OrderFailed), mustStateEvent(11, ingest.EventOrderArchived,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if _, ok := next.Orders[deliveryOrderID]; ok {
		t.Fatal("branchless failed order was kept, want it archived")
	}

	// An order with a branch keeps it, so it is never archived.
	next, _, err = Reduce(tracked(deliveryState(state.OrderFailed, 0)), mustStateEvent(11, ingest.EventOrderArchived,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if _, ok := next.Orders[deliveryOrderID]; !ok {
		t.Fatal("failed order with a branch was archived")
	}
}

func TestCancelledBranchlessTrackedOrderRequeues(t *testing.T) {
	next, _, err := Reduce(branchlessTracked(state.OrderCancelled), mustStateEvent(11, ingest.EventOrderRequeued,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	order := next.Orders[deliveryOrderID]
	if order.Status != state.OrderPending || order.Stages[0].Status != state.StagePending {
		t.Fatalf("order = %s with stage %s, want pending", order.Status, order.Stages[0].Status)
	}
	if order.Delivery == nil || order.Delivery.Tracker != testTrackerRef {
		t.Fatalf("delivery = %+v, want the tracker ref kept", order.Delivery)
	}
}

func TestIssueCancelledExternalOnBranchlessOrderDeletesNoBranch(t *testing.T) {
	next, effects, err := Reduce(branchlessTracked(state.OrderPending), mustStateEvent(11, ingest.EventIssueCancelledExternal,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderCancelled {
		t.Fatalf("status = %s, want cancelled", got)
	}
	assertEffectTypes(t, effects, EffectTrackerWorkpad)
}

func TestOrderCreatedRecordsTrackerRef(t *testing.T) {
	event := func(id ingest.EventID, orderID string, ref *state.TrackerRef) ingest.StateEvent {
		payload := map[string]any{"order_id": orderID, "title": "t", "stages": []map[string]any{{"task_key": "execute"}}}
		if ref != nil {
			payload["tracker_ref"] = ref
		}
		return mustStateEvent(id, ingest.EventOrderCreated, payload, fixtureTime())
	}

	next, effects, err := Reduce(state.State{}, event(1, "ENG-1", &testTrackerRef))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects)
	order := next.Orders["ENG-1"]
	if order.Delivery == nil || order.Delivery.Tracker != testTrackerRef || order.Delivery.Branch != "" {
		t.Fatalf("delivery = %+v, want only the tracker ref", order.Delivery)
	}
	if err := next.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}

	next, _, err = Reduce(next, event(2, "schedule", nil))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders["schedule"].Delivery; got != nil {
		t.Fatalf("schedule delivery = %+v, want nil", got)
	}
}
