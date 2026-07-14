package reducer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

const deliveryOrderID = "d1"

// deliveryState returns one delivery order in status, with stages shaped to
// match that status, and a PR numbered prNumber (0 for none).
func deliveryState(status state.OrderLifecycleStatus, prNumber int) state.State {
	running := func(index int, kind state.StageKind) state.StageNode {
		return state.StageNode{StageIndex: index, TaskKey: "execute", Kind: kind, Status: state.StageRunning, Attempts: []state.AttemptNode{
			{AttemptID: "attempt-" + string(rune('a'+index)), SessionID: "session", Status: state.AttemptRunning},
		}}
	}
	var stages []state.StageNode
	switch status {
	case state.OrderPending:
		stages = []state.StageNode{stageNode(0, "execute", "", state.StagePending)}
	case state.OrderActive:
		stages = []state.StageNode{running(0, state.StageKindWork)}
	case state.OrderInReview, state.OrderCompleted:
		stages = []state.StageNode{stageNode(0, "execute", "", state.StageCompleted)}
	case state.OrderLanding:
		stages = []state.StageNode{stageNode(0, "execute", "", state.StageCompleted), running(1, state.StageKindLand)}
	case state.OrderFailed:
		stages = []state.StageNode{stageNode(0, "execute", "", state.StageFailed)}
	case state.OrderCancelled:
		stages = []state.StageNode{stageNode(0, "execute", "", state.StageCancelled)}
	}
	return state.State{
		Orders: map[string]state.OrderNode{
			deliveryOrderID: {
				OrderID: deliveryOrderID,
				Status:  status,
				Stages:  stages,
				Delivery: &state.OrderDeliveryNode{
					Branch:   "polaris/d1",
					BaseSHA:  "base",
					HeadSHA:  "head",
					PRNumber: prNumber,
				},
			},
		},
		LastEventID: "10",
	}
}

var allOrderStatuses = []state.OrderLifecycleStatus{
	state.OrderPending,
	state.OrderActive,
	state.OrderInReview,
	state.OrderLanding,
	state.OrderCompleted,
	state.OrderFailed,
	state.OrderCancelled,
}

// TestDeliveryTransitionTable applies every PR lifecycle event to a delivery
// order in every status. Each result must validate, and applying the same
// event again must change nothing.
func TestDeliveryTransitionTable(t *testing.T) {
	type outcome struct {
		status  state.OrderLifecycleStatus
		effects []EffectType
	}
	noop := func(status state.OrderLifecycleStatus) outcome { return outcome{status: status} }
	deleteOnly := []EffectType{EffectDeleteBranch}
	closeAndDelete := []EffectType{EffectGitHubClosePR, EffectDeleteBranch}

	events := []struct {
		name      ingest.EventType
		prNumber  int // PR the order starts with
		payload   map[string]any
		transform func(state.OrderLifecycleStatus) outcome
		check     func(*testing.T, state.OrderNode, state.OrderLifecycleStatus)
	}{
		{
			name:     ingest.EventPROpened,
			prNumber: 0,
			payload:  map[string]any{"order_id": deliveryOrderID, "pr_number": 9, "pr_url": "https://github.com/o/r/pull/9", "draft": true},
			transform: func(s state.OrderLifecycleStatus) outcome {
				return noop(s)
			},
			check: func(t *testing.T, order state.OrderNode, from state.OrderLifecycleStatus) {
				want := 9
				if from.IsTerminal() {
					want = 0
				}
				if order.Delivery.PRNumber != want {
					t.Fatalf("pr_number = %d, want %d", order.Delivery.PRNumber, want)
				}
				if want > 0 && (order.Delivery.PRURL != "https://github.com/o/r/pull/9" || !order.Delivery.PRDraft) {
					t.Fatalf("delivery = %+v, want url and draft set", *order.Delivery)
				}
			},
		},
		{
			name:     ingest.EventPRUpdated,
			prNumber: 7,
			payload:  map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "draft": true},
			transform: func(s state.OrderLifecycleStatus) outcome {
				return noop(s)
			},
			check: func(t *testing.T, order state.OrderNode, from state.OrderLifecycleStatus) {
				if order.Delivery.PRDraft == from.IsTerminal() {
					t.Fatalf("pr_draft = %t from %q", order.Delivery.PRDraft, from)
				}
			},
		},
		{
			name:     ingest.EventPRMerged,
			prNumber: 7,
			payload:  map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "merge_sha": "merged"},
			transform: func(s state.OrderLifecycleStatus) outcome {
				if s == state.OrderInReview || s == state.OrderLanding {
					return outcome{status: state.OrderCompleted, effects: deleteOnly}
				}
				return noop(s)
			},
		},
		{
			name:     ingest.EventPRClosed,
			prNumber: 7,
			payload:  map[string]any{"order_id": deliveryOrderID, "pr_number": 7},
			transform: func(s state.OrderLifecycleStatus) outcome {
				if s.IsTerminal() {
					return noop(s)
				}
				return outcome{status: state.OrderCancelled, effects: deleteOnly}
			},
		},
		{
			name:     ingest.EventIssueCancelledExternal,
			prNumber: 7,
			payload:  map[string]any{"order_id": deliveryOrderID},
			transform: func(s state.OrderLifecycleStatus) outcome {
				if s.IsTerminal() {
					return noop(s)
				}
				return outcome{status: state.OrderCancelled, effects: closeAndDelete}
			},
		},
	}

	for _, ev := range events {
		for _, from := range allOrderStatuses {
			t.Run(string(ev.name)+"/"+string(from), func(t *testing.T) {
				current := deliveryState(from, ev.prNumber)
				want := ev.transform(from)

				next, effects, err := Reduce(current, mustStateEvent(11, ev.name, ev.payload, fixtureTime()))
				if err != nil {
					t.Fatalf("reduce: %v", err)
				}
				if err := next.Validate(); err != nil {
					t.Fatalf("validate: %v", err)
				}
				order := next.Orders[deliveryOrderID]
				if order.Status != want.status {
					t.Fatalf("status = %q, want %q", order.Status, want.status)
				}
				assertEffectTypes(t, effects, want.effects...)
				if order.Status.IsTerminal() {
					for _, stage := range order.Stages {
						if !stage.Status.IsTerminal() {
							t.Fatalf("stage %d is %q in a %q order", stage.StageIndex, stage.Status, order.Status)
						}
					}
				}
				if ev.check != nil {
					ev.check(t, order, from)
				}

				again, effects, err := Reduce(next, mustStateEvent(12, ev.name, ev.payload, fixtureTime()))
				if err != nil {
					t.Fatalf("reduce again: %v", err)
				}
				if len(effects) != 0 || !reflect.DeepEqual(again, next) {
					t.Fatalf("second %s changed state or emitted %d effects", ev.name, len(effects))
				}
			})
		}
	}
}

// TestPRMergedCompletesRunningLandStage checks that the land stage that
// performed the merge completes with all its live attempts (normal and
// adopted), while a leftover pending stage is skipped.
func TestPRMergedCompletesRunningLandStage(t *testing.T) {
	current := deliveryState(state.OrderLanding, 7)
	order := current.Orders[deliveryOrderID]
	order.Stages[1].Attempts = append(order.Stages[1].Attempts,
		state.AttemptNode{AttemptID: "attempt-adopted", SessionID: "session", Status: state.AttemptRunning})
	order.Stages = append(order.Stages, stageNode(2, "test-proof", "", state.StagePending))
	current.Orders[deliveryOrderID] = order

	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventPRMerged,
		map[string]any{"order_id": deliveryOrderID, "pr_number": 7}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	got := next.Orders[deliveryOrderID]
	if got.Status != state.OrderCompleted {
		t.Fatalf("order = %q, want completed", got.Status)
	}
	land := got.Stages[1]
	if land.Status != state.StageCompleted {
		t.Fatalf("land stage = %q, want completed", land.Status)
	}
	if len(land.Attempts) != 2 {
		t.Fatalf("land attempts = %d, want 2", len(land.Attempts))
	}
	for _, attempt := range land.Attempts {
		if attempt.Status != state.AttemptCompleted {
			t.Fatalf("attempt %s = %q, want completed", attempt.AttemptID, attempt.Status)
		}
	}
	if pending := got.Stages[2].Status; pending != state.StageSkipped {
		t.Fatalf("pending stage = %q, want skipped", pending)
	}
	if err := next.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// TestPRMergedAtUntestedHeadCompletesWithWarning checks that a PR merged at
// a head other than the recorded one still completes the order, records
// merged_untested_head, and keeps HeadSHA local; a merge at the recorded
// head records nothing.
func TestPRMergedAtUntestedHeadCompletesWithWarning(t *testing.T) {
	for head, wantError := range map[string]string{"other-head": "merged_untested_head", "head": "", "": ""} {
		t.Run("head "+head, func(t *testing.T) {
			next, _, err := Reduce(deliveryState(state.OrderLanding, 7), mustStateEvent(11, ingest.EventPRMerged,
				map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "merge_sha": "m", "head_sha": head}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			order := next.Orders[deliveryOrderID]
			if order.Status != state.OrderCompleted {
				t.Fatalf("status = %q, want completed", order.Status)
			}
			if order.Delivery.LastLandError != wantError || order.Delivery.HeadSHA != "head" {
				t.Fatalf("delivery = %+v, want last_land_error %q and the local head", *order.Delivery, wantError)
			}
		})
	}
}

func TestPREventsIgnoreOtherPRNumbers(t *testing.T) {
	for _, eventType := range []ingest.EventType{ingest.EventPRUpdated, ingest.EventPRMerged, ingest.EventPRClosed} {
		t.Run(string(eventType), func(t *testing.T) {
			current := deliveryState(state.OrderInReview, 7)
			next, effects, err := Reduce(current, mustStateEvent(11, eventType,
				map[string]any{"order_id": deliveryOrderID, "pr_number": 8, "draft": true}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if len(effects) != 0 || !reflect.DeepEqual(next, current) {
				t.Fatalf("event for another PR changed state or emitted %d effects", len(effects))
			}
		})
	}
}

func TestPROpenedKeepsExistingPR(t *testing.T) {
	current := deliveryState(state.OrderActive, 7)
	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventPROpened,
		map[string]any{"order_id": deliveryOrderID, "pr_number": 9, "pr_url": "u", "draft": true}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if !reflect.DeepEqual(next, current) {
		t.Fatalf("pr_opened replaced an existing PR: %+v", *next.Orders[deliveryOrderID].Delivery)
	}
}

func TestPRUpdatedNeverChangesHeadSHA(t *testing.T) {
	next, _, err := Reduce(deliveryState(state.OrderInReview, 7), mustStateEvent(11, ingest.EventPRUpdated,
		map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "draft": true, "head_sha": "remote"}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	delivery := next.Orders[deliveryOrderID].Delivery
	if !delivery.PRDraft || delivery.HeadSHA != "head" {
		t.Fatalf("delivery = %+v, want draft set and head_sha kept", *delivery)
	}
}

func TestIssueCancelledExternalWithoutPRSkipsClosePR(t *testing.T) {
	next, effects, err := Reduce(deliveryState(state.OrderActive, 0), mustStateEvent(11, ingest.EventIssueCancelledExternal,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderCancelled {
		t.Fatalf("status = %q, want cancelled", got)
	}
	assertEffectTypes(t, effects, EffectDeleteBranch)
}

func TestIssueCancelledExternalIgnoresNonDeliveryOrder(t *testing.T) {
	current := deliveryState(state.OrderActive, 0)
	order := current.Orders[deliveryOrderID]
	order.Delivery = nil
	current.Orders[deliveryOrderID] = order
	next, effects, err := Reduce(current, mustStateEvent(11, ingest.EventIssueCancelledExternal,
		map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 || !reflect.DeepEqual(next, current) {
		t.Fatalf("non-delivery order changed or emitted %d effects", len(effects))
	}
}

func stageCompletedEvent(stageIndex int, headSHA string) ingest.StateEvent {
	return mustStateEvent(11, ingest.EventStageCompleted, map[string]any{
		"order_id": deliveryOrderID, "stage_index": stageIndex, "head_sha": headSHA,
	}, fixtureTime())
}

func TestStageCompletedMovesDeliveryOrderToReview(t *testing.T) {
	next, effects, err := Reduce(deliveryState(state.OrderActive, 0), stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if err := next.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	order := next.Orders[deliveryOrderID]
	if order.Status != state.OrderInReview {
		t.Fatalf("status = %q, want in_review", order.Status)
	}
	if order.Delivery.HeadSHA != "new-head" || !order.Delivery.ReviewRequestedAt.Equal(fixtureTime()) {
		t.Fatalf("delivery = %+v, want head_sha and review_requested_at set", *order.Delivery)
	}
	assertEffectTypes(t, effects, EffectPublishPR)

	again, effects, err := Reduce(next, stageCompletedEvent(0, "newer-head"))
	if err != nil {
		t.Fatalf("reduce again: %v", err)
	}
	if len(effects) != 0 || !reflect.DeepEqual(again, next) {
		t.Fatal("second stage_completed changed state")
	}
}

func TestStageCompletedWithoutChangesCompletesDeliveryOrder(t *testing.T) {
	next, effects, err := Reduce(deliveryState(state.OrderActive, 0), stageCompletedEvent(0, "base"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderCompleted {
		t.Fatalf("status = %q, want completed", got)
	}
	assertEffectTypes(t, effects, EffectWriteProjection, EffectAck)
}

// TestStageCompletedRecordsRebasedBase checks that a stage which rebased the
// order branch moves BaseSHA to the base it reports, so the review diff
// shows only the branch's own changes. A malformed base is ignored. A base
// equal to the new head of a branch that had commits means the rebase found
// every change already upstream, which closes the order as landed.
func TestStageCompletedRecordsRebasedBase(t *testing.T) {
	const (
		oldBase = "1111111111111111111111111111111111111111"
		oldHead = "2222222222222222222222222222222222222222"
		newBase = "3333333333333333333333333333333333333333"
		newHead = "4444444444444444444444444444444444444444"
	)
	tests := []struct {
		name     string
		head     string
		base     string
		wantBase string
		want     state.OrderLifecycleStatus
	}{
		{name: "rebased onto new base", head: newHead, base: newBase, wantBase: newBase, want: state.OrderInReview},
		{name: "no base reported", head: newHead, base: "", wantBase: oldBase, want: state.OrderInReview},
		{name: "abbreviated base", head: newHead, base: "3333333", wantBase: oldBase, want: state.OrderInReview},
		{name: "option-like base", head: newHead, base: "--output=x", wantBase: oldBase, want: state.OrderInReview},
		{name: "uppercase base", head: newHead, base: strings.ToUpper("abcdef1234567890abcdef1234567890abcdef12"), wantBase: oldBase, want: state.OrderInReview},
		{name: "every commit dropped", head: newBase, base: newBase, wantBase: newBase, want: state.OrderCompleted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current := deliveryState(state.OrderActive, 7)
			order := current.Orders[deliveryOrderID]
			order.Delivery.BaseSHA = oldBase
			order.Delivery.HeadSHA = oldHead
			current.Orders[deliveryOrderID] = order

			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventStageCompleted, map[string]any{
				"order_id": deliveryOrderID, "stage_index": 0, "head_sha": tt.head, "base_sha": tt.base,
			}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			got := next.Orders[deliveryOrderID]
			if got.Delivery.BaseSHA != tt.wantBase || got.Delivery.HeadSHA != tt.head {
				t.Fatalf("delivery = %+v, want base %s head %s", *got.Delivery, tt.wantBase, tt.head)
			}
			if got.Status != tt.want {
				t.Fatalf("status = %q, want %q", got.Status, tt.want)
			}
		})
	}
}

// TestStageCompletedBaseOnUnchangedBranchCompletes checks that a branch with
// no commits of its own, moved to a new base, still has no changes.
func TestStageCompletedBaseOnUnchangedBranchCompletes(t *testing.T) {
	const (
		oldBase = "1111111111111111111111111111111111111111"
		newBase = "3333333333333333333333333333333333333333"
	)
	current := deliveryState(state.OrderActive, 0)
	order := current.Orders[deliveryOrderID]
	order.Delivery.BaseSHA = oldBase
	order.Delivery.HeadSHA = oldBase
	current.Orders[deliveryOrderID] = order

	next, _, err := Reduce(current, mustStateEvent(11, ingest.EventStageCompleted, map[string]any{
		"order_id": deliveryOrderID, "stage_index": 0, "head_sha": newBase, "base_sha": newBase,
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	got := next.Orders[deliveryOrderID]
	if got.Status != state.OrderCompleted || got.Delivery.BaseSHA != newBase {
		t.Fatalf("order = %q base %s, want completed on %s", got.Status, got.Delivery.BaseSHA, newBase)
	}
}

func TestStageCompletedWithoutDeliveryCompletesOrder(t *testing.T) {
	current := deliveryState(state.OrderActive, 0)
	order := current.Orders[deliveryOrderID]
	order.Delivery = nil
	current.Orders[deliveryOrderID] = order
	next, effects, err := Reduce(current, stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderCompleted {
		t.Fatalf("status = %q, want completed", got)
	}
	assertEffectTypes(t, effects, EffectWriteProjection, EffectAck)
}

func TestStageCompletedKeepsLandingOrderLanding(t *testing.T) {
	next, effects, err := Reduce(deliveryState(state.OrderLanding, 7), stageCompletedEvent(1, ""))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if err := next.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	order := next.Orders[deliveryOrderID]
	if order.Status != state.OrderLanding || order.Stages[1].Status != state.StageCompleted {
		t.Fatalf("order = %q, land stage = %q; want landing and completed", order.Status, order.Stages[1].Status)
	}
	if order.Delivery.HeadSHA != "head" {
		t.Fatalf("head_sha = %q, want unchanged without a payload head", order.Delivery.HeadSHA)
	}
	assertEffectTypes(t, effects)
}

// TestLandingSurvivesStageActivation checks that every handler that marks an
// order active leaves a landing order landing while its land stage runs.
func TestLandingSurvivesStageActivation(t *testing.T) {
	landingWithPendingLand := func() state.State {
		current := deliveryState(state.OrderLanding, 7)
		order := current.Orders[deliveryOrderID]
		order.Stages[1] = state.StageNode{StageIndex: 1, TaskKey: "land", Kind: state.StageKindLand, Status: state.StagePending}
		current.Orders[deliveryOrderID] = order
		return current
	}
	landingWithRunningLand := func() state.State {
		current := deliveryState(state.OrderLanding, 7)
		order := current.Orders[deliveryOrderID]
		order.Stages = append(order.Stages, state.StageNode{StageIndex: 2, TaskKey: "reflect", Status: state.StagePending})
		current.Orders[deliveryOrderID] = order
		return current
	}

	cases := []struct {
		name    string
		current state.State
		event   ingest.EventType
		payload map[string]any
	}{
		{"dispatch_requested", landingWithPendingLand(), ingest.EventDispatchRequested,
			map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "attempt_id": "land-1"}},
		{"dispatch_completed", landingWithPendingLand(), ingest.EventDispatchCompleted,
			map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "attempt_id": "land-1", "session_id": "s"}},
		{"session_adopted", landingWithPendingLand(), ingest.EventSessionAdopted,
			map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "attempt_id": "land-1", "session_id": "s"}},
		{"stage_review_parked", landingWithPendingLand(), ingest.EventStageReviewParked,
			map[string]any{"order_id": deliveryOrderID, "stage_index": 1}},
		{"stage_completed", landingWithRunningLand(), ingest.EventStageCompleted,
			map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "head_sha": "head"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, _, err := Reduce(tc.current, mustStateEvent(11, tc.event, tc.payload, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if got := next.Orders[deliveryOrderID].Status; got != state.OrderLanding {
				t.Fatalf("status = %q, want landing", got)
			}
		})
	}
}

func TestStageReviewParkedRecordsReason(t *testing.T) {
	cases := []struct {
		name      string
		attemptID string
		attempts  int
	}{
		{"cook's own stage message parks its running attempt", "attempt-a", 1},
		{"park-review without a running attempt adds one", "", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{
				"order_id":    deliveryOrderID,
				"stage_index": 0,
				"attempt_id":  tc.attemptID,
				"reason":      "  blocked by stage message: needs an API key \n",
			}
			next, _, err := Reduce(deliveryState(state.OrderActive, 0), mustStateEvent(11, ingest.EventStageReviewParked, payload, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			stage := next.Orders[deliveryOrderID].Stages[0]
			if stage.Status != state.StageReview {
				t.Fatalf("stage status = %q, want review", stage.Status)
			}
			if len(stage.Attempts) != tc.attempts {
				t.Fatalf("attempts = %d, want %d", len(stage.Attempts), tc.attempts)
			}
			if got := stage.Attempts[len(stage.Attempts)-1].Reason; got != "blocked by stage message: needs an API key" {
				t.Fatalf("reason = %q, want the trimmed blocking message", got)
			}
		})
	}
}

func TestOrderBranchCreatedSetsDelivery(t *testing.T) {
	current := deliveryState(state.OrderActive, 0)
	order := current.Orders[deliveryOrderID]
	order.Delivery = &state.OrderDeliveryNode{Tracker: state.TrackerRef{Provider: "local", ID: "d1", Key: "d1"}}
	current.Orders[deliveryOrderID] = order
	payload := map[string]any{"order_id": deliveryOrderID, "branch": "polaris/d1-fix", "base_sha": "base"}

	next, effects, err := Reduce(current, mustStateEvent(11, ingest.EventOrderBranchCreated, payload, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(effects) != 0 {
		t.Fatalf("effects = %d, want none", len(effects))
	}
	want := state.OrderDeliveryNode{
		Branch:  "polaris/d1-fix",
		BaseSHA: "base",
		HeadSHA: "base",
		Tracker: state.TrackerRef{Provider: "local", ID: "d1", Key: "d1"},
	}
	if got := *next.Orders[deliveryOrderID].Delivery; !reflect.DeepEqual(got, want) {
		t.Fatalf("delivery = %+v, want %+v", got, want)
	}

	again, _, err := Reduce(next, mustStateEvent(12, ingest.EventOrderBranchCreated,
		map[string]any{"order_id": deliveryOrderID, "branch": "polaris/other", "base_sha": "other"}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce again: %v", err)
	}
	if !reflect.DeepEqual(again, next) {
		t.Fatal("a second order_branch_created replaced the branch")
	}
}

func TestOrderBranchCreatedIgnoredForTerminalOrder(t *testing.T) {
	for _, status := range []state.OrderLifecycleStatus{state.OrderCompleted, state.OrderFailed, state.OrderCancelled} {
		t.Run(string(status), func(t *testing.T) {
			current := deliveryState(status, 0)
			order := current.Orders[deliveryOrderID]
			order.Delivery = nil
			current.Orders[deliveryOrderID] = order
			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventOrderBranchCreated,
				map[string]any{"order_id": deliveryOrderID, "branch": "polaris/d1", "base_sha": "base"}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if next.Orders[deliveryOrderID].Delivery != nil {
				t.Fatal("terminal order got a delivery")
			}
		})
	}
}

func TestDispatchActivatesPendingOrder(t *testing.T) {
	next, _, err := Reduce(deliveryState(state.OrderPending, 0), mustStateEvent(11, ingest.EventDispatchRequested,
		map[string]any{"order_id": deliveryOrderID, "stage_index": 0}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderActive {
		t.Fatalf("status = %q, want active", got)
	}
}
