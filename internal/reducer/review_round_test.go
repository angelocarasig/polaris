package reducer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// reviewSequence drives one delivery order through a sequence of events,
// validating state after each one.
type reviewSequence struct {
	t       *testing.T
	state   state.State
	effects []Effect
	nextID  ingest.EventID
}

// newReviewSequence starts with a delivery order in review round 0: a work
// stage and a proof stage, both completed, and PR #7 open.
func newReviewSequence(t *testing.T) *reviewSequence {
	t.Helper()
	return &reviewSequence{
		t:      t,
		nextID: 100,
		state: state.State{
			Orders: map[string]state.OrderNode{
				deliveryOrderID: {
					OrderID: deliveryOrderID,
					Status:  state.OrderInReview,
					Stages: []state.StageNode{
						{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted},
						{StageIndex: 1, TaskKey: "test-proof", Skill: "test-proof", Kind: state.StageKindProof, Status: state.StageCompleted},
					},
					Delivery: &state.OrderDeliveryNode{
						Branch:            "polaris/d1",
						BaseSHA:           "base",
						HeadSHA:           "head",
						PRNumber:          7,
						ReviewRequestedAt: fixtureTime(),
					},
				},
			},
		},
	}
}

// track gives the sequence's order a tracker issue.
func (s *reviewSequence) track() {
	order := s.order()
	order.Delivery.Tracker = testTrackerRef
	s.state.Orders[deliveryOrderID] = order
}

// at returns the time of the sequence's next event.
func (s *reviewSequence) at() time.Time {
	return fixtureTime().Add(time.Duration(s.nextID) * time.Minute)
}

func (s *reviewSequence) apply(eventType ingest.EventType, payload map[string]any) {
	s.t.Helper()
	next, effects, err := Reduce(s.state, mustStateEvent(s.nextID, eventType, payload, s.at()))
	if err != nil {
		s.t.Fatalf("reduce %s: %v", eventType, err)
	}
	if err := next.Validate(); err != nil {
		s.t.Fatalf("validate after %s: %v", eventType, err)
	}
	s.nextID++
	s.state, s.effects = next, effects
}

// applyIgnored applies an event that must change nothing.
func (s *reviewSequence) applyIgnored(eventType ingest.EventType, payload map[string]any) {
	s.t.Helper()
	before := s.state
	s.apply(eventType, payload)
	if len(s.effects) != 0 || !reflect.DeepEqual(s.state, before) {
		s.t.Fatalf("%s %v changed state or emitted %d effects", eventType, payload, len(s.effects))
	}
}

func (s *reviewSequence) approve(round int) {
	s.t.Helper()
	s.apply(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": round, "head_sha": "head"})
}

func (s *reviewSequence) rework(round int, summary string) {
	s.t.Helper()
	s.apply(ingest.EventReviewReworkExternal, map[string]any{
		"order_id": deliveryOrderID, "review_round": round, "head_sha": "head", "feedback_summary": summary,
	})
}

// dispatch starts a session on the stage at index, as the loop does before
// the stage can complete.
func (s *reviewSequence) dispatch(index int) {
	s.t.Helper()
	s.apply(ingest.EventDispatchCompleted, map[string]any{
		"order_id": deliveryOrderID, "stage_index": index,
		"attempt_id": fmt.Sprintf("%s-%d-attempt-0", deliveryOrderID, index), "session_id": fmt.Sprintf("s-%d", index),
	})
}

// completeRemaining runs every pending stage in order, each completing with
// a new head commit.
func (s *reviewSequence) completeRemaining() {
	s.t.Helper()
	for _, stage := range s.order().Stages {
		if stage.Status.IsTerminal() {
			continue
		}
		s.dispatch(stage.StageIndex)
		s.apply(ingest.EventStageCompleted, map[string]any{
			"order_id": deliveryOrderID, "stage_index": stage.StageIndex,
			"head_sha": "head-" + stage.TaskKey,
		})
	}
}

func (s *reviewSequence) failLand(outcome string) {
	s.t.Helper()
	stages := s.order().Stages
	land := stages[len(stages)-1]
	if land.Kind != state.StageKindLand {
		s.t.Fatalf("last stage = %+v, want land", land)
	}
	s.apply(ingest.EventStageFailed, map[string]any{
		"order_id": deliveryOrderID, "stage_index": land.StageIndex,
		"error": "cook exited with status failed", "land_outcome": outcome,
	})
}

func (s *reviewSequence) order() state.OrderNode {
	return s.state.Orders[deliveryOrderID]
}

func (s *reviewSequence) requireStatus(want state.OrderLifecycleStatus, round int) {
	s.t.Helper()
	order := s.order()
	if order.Status != want || order.Delivery.ReviewRound != round {
		s.t.Fatalf("order = %q in round %d, want %q in round %d", order.Status, order.Delivery.ReviewRound, want, round)
	}
}

// requireStages checks the order's stages as "task_key:status" pairs.
func (s *reviewSequence) requireStages(want ...string) {
	s.t.Helper()
	got := stageKeys(s.order().Stages)
	if !reflect.DeepEqual(got, want) {
		s.t.Fatalf("stages = %v, want %v", got, want)
	}
}

func TestReviewApproveLandMergeCompletes(t *testing.T) {
	s := newReviewSequence(t)

	s.approve(0)
	s.requireStatus(state.OrderLanding, 0)
	s.requireStages("execute:completed", "test-proof:completed", "land:pending")
	assertEffectTypes(t, s.effects)
	if land := s.order().Stages[2]; land.Kind != state.StageKindLand || land.Status != state.StagePending {
		t.Fatalf("land stage = %+v, want pending land", land)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderLanding, 0)
	assertEffectTypes(t, s.effects)

	s.apply(ingest.EventPRMerged, map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "merge_sha": "m"})
	s.requireStatus(state.OrderCompleted, 0)
	assertEffectTypes(t, s.effects, EffectDeleteBranch)
}

func TestReviewReworkTwiceThenApprove(t *testing.T) {
	s := newReviewSequence(t)

	s.rework(0, "rename the flag")
	s.requireStatus(state.OrderActive, 1)
	s.requireStages("execute:completed", "test-proof:completed", "execute:pending", "test-proof:pending")
	assertEffectTypes(t, s.effects)
	order := s.order()
	if order.Delivery.LastExternalState != "rework" || order.Delivery.LastExternalRound != 0 {
		t.Fatalf("delivery = %+v, want last external rework in round 0", *order.Delivery)
	}
	if want := "rework round 1 · PR #7 · feedback since 2026-02-28T18:30:00Z · rename the flag"; order.Stages[2].ExtraPrompt != want {
		t.Fatalf("rework prompt = %q, want %q", order.Stages[2].ExtraPrompt, want)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 1)
	assertEffectTypes(t, s.effects, EffectPublishPR)
	reviewAt := s.order().Delivery.ReviewRequestedAt

	s.rework(1, "add a test")
	s.requireStatus(state.OrderActive, 2)
	s.requireStages("execute:completed", "test-proof:completed", "execute:completed", "test-proof:completed",
		"execute:pending", "test-proof:pending")
	if want := "rework round 2 · PR #7 · feedback since " + reviewAt.UTC().Format(time.RFC3339) + " · add a test"; s.order().Stages[4].ExtraPrompt != want {
		t.Fatalf("rework prompt = %q, want %q", s.order().Stages[4].ExtraPrompt, want)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 2)

	s.approve(2)
	s.requireStatus(state.OrderLanding, 2)
	if land := s.order().Stages[6]; land.Kind != state.StageKindLand || land.ReviewRound != 2 {
		t.Fatalf("land stage = %+v, want land in round 2", land)
	}
}

func TestReviewLandConflictResolvesAndReturnsToReview(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)

	s.failLand("conflict")
	s.requireStatus(state.OrderActive, 0)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed", "resolve:pending", "test-proof:pending")
	assertEffectTypes(t, s.effects)
	if got := s.order().Delivery.LastLandError; got != "conflict" {
		t.Fatalf("last_land_error = %q, want conflict", got)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)
	if got := s.order().Delivery.HeadSHA; got != "head-test-proof" {
		t.Fatalf("head_sha = %q, want the re-proved head", got)
	}
}

// TestResolveFindingEverythingUpstreamClosesOrder checks that a resolve
// stage whose rebase drops every commit (head equals the new base) closes
// the order as landed upstream, as a zero-commit rebase_completed does: a
// PR comment, the PR closed, the branch deleted and the issue done, with
// the remaining proof stages skipped.
func TestResolveFindingEverythingUpstreamClosesOrder(t *testing.T) {
	const newBase = "3333333333333333333333333333333333333333"
	s := newReviewSequence(t)
	s.track()
	s.approve(0)
	s.failLand("conflict")
	s.requireStages("execute:completed", "test-proof:completed", "land:failed", "resolve:pending", "test-proof:pending")

	s.dispatch(3)
	s.apply(ingest.EventStageCompleted, map[string]any{
		"order_id": deliveryOrderID, "stage_index": 3, "head_sha": newBase, "base_sha": newBase,
	})
	s.requireStatus(state.OrderCompleted, 0)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed", "resolve:completed", "test-proof:skipped")
	assertEffectTypes(t, s.effects, EffectGitHubPRComment, EffectGitHubClosePR, EffectDeleteBranch, EffectTrackerTransition)
	var comment GitHubPRCommentPayload
	if err := json.Unmarshal(s.effects[0].Payload, &comment); err != nil || comment.PRNumber != 7 ||
		comment.Body != fmt.Sprintf(landedUpstreamComment, newBase) {
		t.Fatalf("comment = %+v, %v", comment, err)
	}
	var transition TrackerTransitionPayload
	if err := json.Unmarshal(s.effects[3].Payload, &transition); err != nil || transition.To != "done" {
		t.Fatalf("transition = %+v, %v", transition, err)
	}
	if d := s.order().Delivery; d.BaseSHA != newBase || d.HeadSHA != newBase {
		t.Fatalf("delivery = %+v, want base and head %s", *d, newBase)
	}
}

// TestLandRebaseFindingEverythingUpstreamClosesOrder checks the same for a
// land that rebased, found nothing left, and failed.
func TestLandRebaseFindingEverythingUpstreamClosesOrder(t *testing.T) {
	const newBase = "3333333333333333333333333333333333333333"
	s := newReviewSequence(t)
	s.approve(0)
	land := s.order().Stages[len(s.order().Stages)-1]

	s.apply(ingest.EventStageFailed, map[string]any{
		"order_id": deliveryOrderID, "stage_index": land.StageIndex,
		"land_outcome": "ci_failed", "head_sha": newBase, "base_sha": newBase,
	})
	s.requireStatus(state.OrderCompleted, 0)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed")
	assertEffectTypes(t, s.effects, EffectGitHubPRComment, EffectGitHubClosePR, EffectDeleteBranch)
}

func TestReviewLandCIFailedReturnsToReview(t *testing.T) {
	for _, outcome := range []string{"ci_failed", "unaddressed_comments", "something-new", ""} {
		t.Run(outcome, func(t *testing.T) {
			s := newReviewSequence(t)
			s.approve(0)

			failedAt := s.at()
			s.failLand(outcome)
			s.requireStatus(state.OrderInReview, 1)
			s.requireStages("execute:completed", "test-proof:completed", "land:failed")
			// No tracker ref: only the publish.
			assertEffectTypes(t, s.effects, EffectPublishPR)

			delivery := s.order().Delivery
			wantError := outcome
			if wantError == "" {
				wantError = "cook exited with status failed"
			}
			if delivery.LastLandError != wantError || !delivery.ReviewRequestedAt.Equal(failedAt) {
				t.Fatalf("delivery = %+v, want last_land_error %q at %v", *delivery, wantError, failedAt)
			}
		})
	}
}

// TestReviewLandFailedAfterPushReprovesNewHead checks that a land which
// pushed a rebased head and then failed records that head and proves it
// again before the order returns to review, as after a rebase.
func TestReviewLandFailedAfterPushReprovesNewHead(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)
	land := s.order().Stages[len(s.order().Stages)-1]

	s.apply(ingest.EventStageFailed, map[string]any{
		"order_id": deliveryOrderID, "stage_index": land.StageIndex,
		"error": "land: ci_failed", "land_outcome": "ci_failed", "head_sha": "head-rebased",
	})
	s.requireStatus(state.OrderActive, 1)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed", "test-proof:pending")
	delivery := s.order().Delivery
	if delivery.HeadSHA != "head-rebased" || delivery.LastLandError != "ci_failed" {
		t.Fatalf("delivery = %+v, want head-rebased with last_land_error ci_failed", *delivery)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 1)
	assertEffectTypes(t, s.effects, EffectPublishPR)
}

// TestReviewLandFailedAfterRebaseRecordsBase checks that a land which
// rebased onto a moved base before failing records that base with its head.
func TestReviewLandFailedAfterRebaseRecordsBase(t *testing.T) {
	const (
		newBase = "3333333333333333333333333333333333333333"
		newHead = "4444444444444444444444444444444444444444"
	)
	s := newReviewSequence(t)
	s.approve(0)
	land := s.order().Stages[len(s.order().Stages)-1]

	s.apply(ingest.EventStageFailed, map[string]any{
		"order_id": deliveryOrderID, "stage_index": land.StageIndex,
		"land_outcome": "ci_failed", "head_sha": newHead, "base_sha": newBase,
	})
	delivery := s.order().Delivery
	if delivery.BaseSHA != newBase || delivery.HeadSHA != newHead {
		t.Fatalf("delivery = %+v, want base %s head %s", *delivery, newBase, newHead)
	}
}

// TestReviewLandFailedAtSameHeadReturnsToReview checks that a failed land
// whose head did not move goes straight back to review: its proof stands.
func TestReviewLandFailedAtSameHeadReturnsToReview(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)
	land := s.order().Stages[len(s.order().Stages)-1]

	s.apply(ingest.EventStageFailed, map[string]any{
		"order_id": deliveryOrderID, "stage_index": land.StageIndex,
		"land_outcome": "unaddressed_comments", "head_sha": s.order().Delivery.HeadSHA,
	})
	s.requireStatus(state.OrderInReview, 1)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed")
	assertEffectTypes(t, s.effects, EffectPublishPR)
}

func TestReviewLandFailedWithTrackerRefMovesIssueToReview(t *testing.T) {
	s := newReviewSequence(t)
	s.track()
	s.approve(0)

	s.failLand("ci_failed")
	s.requireStatus(state.OrderInReview, 1)
	// The issue moves to In Review only once publish succeeds.
	assertEffectTypes(t, s.effects, EffectTrackerWorkpad, EffectPublishPR)
	s.apply(ingest.EventPRPublished, map[string]any{"order_id": deliveryOrderID, "pr_number": s.order().Delivery.PRNumber})
	assertEffectTypes(t, s.effects, EffectTrackerTransition)
	want := `{"order_id":"d1","tracker_ref":{"provider":"linear","id":"uuid-d1","key":"ENG-1","url":"https://linear.app/x/issue/ENG-1"},"to":"in_review"}`
	if got := string(s.effects[0].Payload); got != want {
		t.Fatalf("tracker_transition payload = %s, want %s", got, want)
	}
}

func TestReviewDuplicateApproveForOldRoundIgnored(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)

	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})

	s.completeRemaining()
	s.apply(ingest.EventPRMerged, map[string]any{"order_id": deliveryOrderID, "pr_number": 7})
	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})
}

func TestReviewApproveForWrongRoundIgnored(t *testing.T) {
	s := newReviewSequence(t)
	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 1})
	s.applyIgnored(ingest.EventReviewReworkExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 1})
}

func TestReviewReworkWhileActiveIgnored(t *testing.T) {
	s := newReviewSequence(t)
	s.rework(0, "first")

	s.applyIgnored(ingest.EventReviewReworkExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})
	s.applyIgnored(ingest.EventReviewReworkExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 1})
	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 1})
}

// TestReviewApproveAfterLandFailureNeedsNewRound checks that the approval
// that started a failed land can't start landing again.
func TestReviewApproveAfterLandFailureNeedsNewRound(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)
	s.failLand("ci_failed")

	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})

	s.approve(1)
	s.requireStatus(state.OrderLanding, 1)
	s.requireStages("execute:completed", "test-proof:completed", "land:failed", "land:pending")
}

// TestReviewReworkClearsLastLandError checks that rework answers the land
// failure that reopened review, so the next round can auto-approve.
func TestReviewReworkClearsLastLandError(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)
	s.failLand("ci_failed")
	if got := s.order().Delivery.LastLandError; got != "ci_failed" {
		t.Fatalf("last_land_error = %q, want ci_failed", got)
	}

	s.rework(1, "fix the flaky test")
	s.requireStatus(state.OrderActive, 2)
	if got := s.order().Delivery.LastLandError; got != "" {
		t.Fatalf("last_land_error after rework = %q, want empty", got)
	}
}

// TestReviewLandRetryMergedClearsLastLandError checks that a land failure
// answered by a new approval, then a successful land, leaves no land error
// on the completed order: the approval clears it, and so does the merge.
func TestReviewLandRetryMergedClearsLastLandError(t *testing.T) {
	s := newReviewSequence(t)
	s.approve(0)
	s.failLand("unaddressed_comments")
	s.requireStatus(state.OrderInReview, 1)
	if got := s.order().Delivery.LastLandError; got != "unaddressed_comments" {
		t.Fatalf("last_land_error = %q, want unaddressed_comments", got)
	}

	s.approve(1)
	s.requireStatus(state.OrderLanding, 1)
	if got := s.order().Delivery.LastLandError; got != "" {
		t.Fatalf("last_land_error after approval = %q, want empty", got)
	}

	s.completeRemaining()
	s.apply(ingest.EventPRMerged, map[string]any{
		"order_id": deliveryOrderID, "pr_number": 7, "merge_sha": "m", "head_sha": s.order().Delivery.HeadSHA,
	})
	s.requireStatus(state.OrderCompleted, 1)
	if got := s.order().Delivery.LastLandError; got != "" {
		t.Fatalf("last_land_error after merge = %q, want empty", got)
	}
}

// TestPRMergedClearsStaleLandError checks that a merge clears a land error
// still recorded on the order, but flags a head nobody proved.
func TestPRMergedClearsStaleLandError(t *testing.T) {
	for _, tt := range []struct {
		name, head, want string
	}{
		{name: "proved head", head: "head", want: ""},
		{name: "untested head", head: "other", want: landMergedUntestedHead},
	} {
		t.Run(tt.name, func(t *testing.T) {
			current := deliveryState(state.OrderInReview, 7)
			current.Orders[deliveryOrderID].Delivery.LastLandError = "ci_failed"
			next, _, err := Reduce(current, mustStateEvent(11, ingest.EventPRMerged, map[string]any{
				"order_id": deliveryOrderID, "pr_number": 7, "merge_sha": "m", "head_sha": tt.head,
			}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			order := next.Orders[deliveryOrderID]
			if order.Status != state.OrderCompleted || order.Delivery.LastLandError != tt.want {
				t.Fatalf("order = %q last_land_error %q, want completed with %q", order.Status, order.Delivery.LastLandError, tt.want)
			}
			if current.Orders[deliveryOrderID].Delivery.LastLandError != "ci_failed" {
				t.Fatal("reduce changed the input state")
			}
		})
	}
}

func TestReviewEventsIgnoreNonDeliveryOrder(t *testing.T) {
	s := newReviewSequence(t)
	order := s.order()
	order.Delivery = nil
	s.state.Orders[deliveryOrderID] = order

	s.applyIgnored(ingest.EventReviewApprovedExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})
	s.applyIgnored(ingest.EventReviewReworkExternal, map[string]any{"order_id": deliveryOrderID, "review_round": 0})
}

func TestStageFailedOnWorkStageStillFailsDeliveryOrder(t *testing.T) {
	next, effects, err := Reduce(deliveryState(state.OrderActive, 7), mustStateEvent(11, ingest.EventStageFailed,
		map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "land_outcome": "conflict"}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderFailed {
		t.Fatalf("status = %q, want failed", got)
	}
	assertEffectTypes(t, effects, EffectCleanup)
}
