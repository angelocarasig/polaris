package reducer

import (
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

func reviewActionEvent(id ingest.EventID, action state.ReviewAction, round int, comment string) ingest.StateEvent {
	return mustStateEvent(id, ingest.EventReviewActionRequested, map[string]any{
		"order_id": deliveryOrderID, "action": action, "round": round, "comment": comment,
	}, fixtureTime())
}

// inReviewRound is a tracked delivery order in review round round, with PR 7.
func inReviewRound(round int) state.State {
	s := tracked(deliveryState(state.OrderInReview, 7))
	order := s.Orders[deliveryOrderID]
	order.Delivery.ReviewRound = round
	s.Orders[deliveryOrderID] = order
	return s
}

func TestReviewActionEmitsEffects(t *testing.T) {
	tests := []struct {
		action  state.ReviewAction
		comment string
		want    []EffectType
		ids     []string
		to      tracker.IssueState
	}{
		{
			action: state.ReviewActionApprove,
			want:   []EffectType{EffectTrackerTransition},
			ids:    []string{"approve:d1:2:tracker_transition"},
			to:     tracker.IssueMerging,
		},
		{
			// Only the comment: the Rework transition waits for it to post
			// (TestReworkTransitionFollowsPostedComment).
			action:  state.ReviewActionRework,
			comment: "Rename the flag",
			want:    []EffectType{EffectGitHubPRComment},
			ids:     []string{"rework:d1:2:github_pr_comment"},
		},
		{
			action: state.ReviewActionClose,
			want:   []EffectType{EffectTrackerTransition, EffectGitHubClosePR},
			ids:    []string{"close:d1:2:tracker_transition", "close:d1:2:github_close_pr"},
			to:     tracker.IssueCancelled,
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			start := inReviewRound(2)
			next, effects, err := Reduce(start, reviewActionEvent(20, tt.action, 2, tt.comment))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			assertEffectTypes(t, effects, tt.want...)
			assertEffectIDs(t, effects, tt.ids...)
			for _, effect := range effects {
				switch effect.Type {
				case EffectTrackerTransition:
					if got := decodePayload[TrackerTransitionPayload](t, effect); got.To != tt.to || got.TrackerRef != testTrackerRef {
						t.Fatalf("transition = %+v, want to %s", got, tt.to)
					}
				case EffectGitHubPRComment:
					want := GitHubPRCommentPayload{OrderID: deliveryOrderID, PRNumber: 7, Body: tt.comment, ReviewRound: 2}
					if got := decodePayload[GitHubPRCommentPayload](t, effect); got != want {
						t.Fatalf("comment = %+v, want %+v", got, want)
					}
				case EffectGitHubClosePR:
					if got := decodePayload[GitHubClosePRPayload](t, effect); got.PRNumber != 7 {
						t.Fatalf("close = %+v", got)
					}
				}
			}

			order := next.Orders[deliveryOrderID]
			// The order waits in review: the poller moves it once the
			// tracker shows the new state.
			if order.Status != state.OrderInReview || order.Delivery.ReviewRound != 2 {
				t.Fatalf("order = %s round %d, want in_review round 2", order.Status, order.Delivery.ReviewRound)
			}
			if want := (state.ReviewActionRequest{Action: tt.action, Round: 2}); order.Delivery.ReviewAction != want {
				t.Fatalf("review action = %+v, want %+v", order.Delivery.ReviewAction, want)
			}

			// Replaying the request, or another action in the same round,
			// changes nothing.
			for _, again := range []state.ReviewAction{tt.action, state.ReviewActionClose} {
				replayed, more, err := Reduce(next, reviewActionEvent(21, again, 2, "again"))
				if err != nil || len(more) != 0 || !reflect.DeepEqual(replayed, next) {
					t.Fatalf("replay %s: effects %d, err %v, state changed %v", again, len(more), err, !reflect.DeepEqual(replayed, next))
				}
			}
		})
	}
}

func TestReviewActionIgnoredOutsideReview(t *testing.T) {
	tests := map[string]struct {
		start state.State
		event ingest.StateEvent
	}{
		"active order": {
			start: tracked(deliveryState(state.OrderActive, 7)),
			event: reviewActionEvent(20, state.ReviewActionApprove, 0, ""),
		},
		"landing order": {
			start: tracked(deliveryState(state.OrderLanding, 7)),
			event: reviewActionEvent(20, state.ReviewActionApprove, 0, ""),
		},
		"earlier round": {
			start: inReviewRound(2),
			event: reviewActionEvent(20, state.ReviewActionApprove, 1, ""),
		},
		"rework without a comment": {
			start: inReviewRound(0),
			event: reviewActionEvent(20, state.ReviewActionRework, 0, "  "),
		},
		"unknown action": {
			start: inReviewRound(0),
			event: reviewActionEvent(20, state.ReviewAction("merge"), 0, ""),
		},
		"rework without a PR": {
			start: tracked(deliveryState(state.OrderInReview, 0)),
			event: reviewActionEvent(20, state.ReviewActionRework, 0, "fix it"),
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			next, effects, err := Reduce(tt.start, tt.event)
			if err != nil || len(effects) != 0 || !reflect.DeepEqual(next, tt.start) {
				t.Fatalf("effects %d, err %v, state changed %v; want nothing", len(effects), err, !reflect.DeepEqual(next, tt.start))
			}
		})
	}
}

// A new round, opened by rework or a land failure, takes a new action.
func TestReviewActionAppliesAgainInNextRound(t *testing.T) {
	start := inReviewRound(0)
	next, _, err := Reduce(start, reviewActionEvent(20, state.ReviewActionApprove, 0, ""))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	order := next.Orders[deliveryOrderID]
	order.Delivery.ReviewRound = 1
	next.Orders[deliveryOrderID] = order

	_, effects, err := Reduce(next, reviewActionEvent(21, state.ReviewActionApprove, 1, ""))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectIDs(t, effects, "approve:d1:1:tracker_transition")
}

func TestReviewActionWithoutTrackerOrPR(t *testing.T) {
	start := deliveryState(state.OrderInReview, 0)
	_, effects, err := Reduce(start, reviewActionEvent(20, state.ReviewActionClose, 0, ""))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects)
}

func TestPublishRetryReplansPublish(t *testing.T) {
	start := inReviewRound(1)
	failed, _, err := Reduce(start, effectFailed(EffectPublishPR, time.Time{}))
	if err != nil || failed.Orders[deliveryOrderID].Delivery.LastPublishError == "" {
		t.Fatalf("publish failure not recorded (err %v)", err)
	}

	retry := mustStateEvent(30, ingest.EventPublishRetryRequested, map[string]any{"order_id": deliveryOrderID}, fixtureTime())
	next, effects, err := Reduce(failed, retry)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects, EffectPublishPR)
	if got := decodePayload[PublishPRPayload](t, effects[0]); got.ReviewRound != 1 || got.Branch == "" {
		t.Fatalf("publish payload = %+v", got)
	}
	if got := next.Orders[deliveryOrderID].Delivery.LastPublishError; got != "" {
		t.Fatalf("last_publish_error = %q, want cleared while retrying", got)
	}

	// A second retry before the first reports does nothing.
	again, more, err := Reduce(next, mustStateEvent(31, ingest.EventPublishRetryRequested, map[string]any{"order_id": deliveryOrderID}, fixtureTime()))
	if err != nil || len(more) != 0 || !reflect.DeepEqual(again, next) {
		t.Fatalf("second retry: effects %d, err %v", len(more), err)
	}
	// So does a retry for an order whose publish never failed.
	if _, more, err := Reduce(start, retry); err != nil || len(more) != 0 {
		t.Fatalf("retry without failure: effects %d, err %v", len(more), err)
	}
}

func commentPosted(id ingest.EventID, round int) ingest.StateEvent {
	return mustStateEvent(id, ingest.EventReviewCommentPosted, map[string]any{
		"order_id": deliveryOrderID, "review_round": round,
	}, fixtureTime())
}

func reviewEffectFailed(id ingest.EventID, effectID string, retryAt time.Time) ingest.StateEvent {
	return mustStateEvent(id, ingest.EventEffectFailed, map[string]any{
		"effect_id": effectID, "order_id": deliveryOrderID, "type": EffectTrackerTransition,
		"error": "linear: HTTP 500", "retry_at": retryAt,
	}, fixtureTime())
}

// The Rework transition is the posted comment's follow-up, so the poller
// never sees Rework without the reviewer's feedback on the PR.
func TestReworkTransitionFollowsPostedComment(t *testing.T) {
	requested, _, err := Reduce(inReviewRound(2), reviewActionEvent(20, state.ReviewActionRework, 2, "Rename the flag"))
	if err != nil {
		t.Fatalf("reduce request: %v", err)
	}

	next, effects, err := Reduce(requested, commentPosted(21, 2))
	if err != nil {
		t.Fatalf("reduce posted: %v", err)
	}
	assertEffectIDs(t, effects, "rework:d1:2:tracker_transition")
	if got := decodePayload[TrackerTransitionPayload](t, effects[0]); got.To != tracker.IssueRework {
		t.Fatalf("transition to %s, want rework", got.To)
	}
	if want := (state.ReviewActionRequest{Action: state.ReviewActionRework, Round: 2}); next.Orders[deliveryOrderID].Delivery.ReviewAction != want {
		t.Fatalf("review action = %+v", next.Orders[deliveryOrderID].Delivery.ReviewAction)
	}

	// A posted comment for another round, or with no rework requested,
	// moves nothing.
	for name, tc := range map[string]struct {
		start state.State
		event ingest.StateEvent
	}{
		"other round":       {requested, commentPosted(22, 1)},
		"nothing requested": {inReviewRound(2), commentPosted(22, 2)},
	} {
		if _, more, err := Reduce(tc.start, tc.event); err != nil || len(more) != 0 {
			t.Fatalf("%s: effects %d, err %v", name, len(more), err)
		}
	}
}

// A comment that fails for good plans no Rework transition, releases the
// round so the reviewer can try again, and records why.
func TestFailedReviewEffectReleasesRound(t *testing.T) {
	requested, _, err := Reduce(inReviewRound(2), reviewActionEvent(20, state.ReviewActionRework, 2, "Rename the flag"))
	if err != nil {
		t.Fatalf("reduce request: %v", err)
	}

	// A failure that will retry keeps the round waiting.
	retrying, effects, err := Reduce(requested, reviewEffectFailed(21, "rework:d1:2:github_pr_comment", fixtureTime().Add(time.Minute)))
	if err != nil || len(effects) != 0 || !retrying.Orders[deliveryOrderID].Delivery.ActionRequestedFor(2) {
		t.Fatalf("retrying failure released the round (effects %d, err %v)", len(effects), err)
	}

	failed, effects, err := Reduce(requested, reviewEffectFailed(22, "rework:d1:2:github_pr_comment", time.Time{}))
	if err != nil {
		t.Fatalf("reduce failure: %v", err)
	}
	assertEffectTypes(t, effects) // no Rework transition
	d := failed.Orders[deliveryOrderID].Delivery
	if d.ActionRequestedFor(2) {
		t.Fatalf("review action = %+v, want released", d.ReviewAction)
	}
	if d.LastReviewActionError != "rework: linear: HTTP 500" {
		t.Fatalf("last_review_action_error = %q", d.LastReviewActionError)
	}
	// A late posted event for the failed attempt moves nothing.
	if _, more, err := Reduce(failed, commentPosted(23, 2)); err != nil || len(more) != 0 {
		t.Fatalf("posted after failure: effects %d, err %v", len(more), err)
	}

	// The retry takes fresh effect IDs and clears the error.
	retried, effects, err := Reduce(failed, reviewActionEvent(24, state.ReviewActionRework, 2, "Rename the flag"))
	if err != nil {
		t.Fatalf("reduce retry: %v", err)
	}
	assertEffectIDs(t, effects, "rework:d1:2:retry1:github_pr_comment")
	if d := retried.Orders[deliveryOrderID].Delivery; d.LastReviewActionError != "" || !d.ActionRequestedFor(2) {
		t.Fatalf("retry delivery = %+v", d)
	}

	// Failures of other effects, or of an earlier attempt, leave it alone.
	for _, id := range []string{"event-9-effect-0", "rework:d1:2:github_pr_comment", "approve:d1:2:tracker_transition"} {
		next, _, err := Reduce(retried, reviewEffectFailed(25, id, time.Time{}))
		if err != nil || !next.Orders[deliveryOrderID].Delivery.ActionRequestedFor(2) {
			t.Fatalf("failure of %s released the retry (err %v)", id, err)
		}
	}
}
