package reducer

import (
	"encoding/json"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// plannedTransitions returns the targets of the tracker transitions in effects,
// in order.
func plannedTransitions(t *testing.T, effects []Effect) []tracker.IssueState {
	t.Helper()
	var out []tracker.IssueState
	for _, effect := range effects {
		if effect.Type != EffectTrackerTransition {
			continue
		}
		var payload TrackerTransitionPayload
		if err := json.Unmarshal(effect.Payload, &payload); err != nil {
			t.Fatalf("decode tracker_transition: %v", err)
		}
		out = append(out, payload.To)
	}
	return out
}

// TestPRPublishedAfterReviewActionKeepsIssue replays gate 53's order 4: the
// reviewer closed the order while its publish_pr ran. The publish's
// pr_published follow-up then arrived and planned In Review, which ran after
// the close's Cancelled and reopened the issue. Once the reviewer acted in
// the round, pr_published plans no transition; an action that failed for good
// no longer counts.
func TestPRPublishedAfterReviewActionKeepsIssue(t *testing.T) {
	tests := []struct {
		name   string
		action state.ReviewActionRequest
		want   []tracker.IssueState
	}{
		{name: "no action", want: []tracker.IssueState{tracker.IssueInReview}},
		{name: "close", action: state.ReviewActionRequest{Action: state.ReviewActionClose}},
		{name: "approve", action: state.ReviewActionRequest{Action: state.ReviewActionApprove}},
		{name: "rework", action: state.ReviewActionRequest{Action: state.ReviewActionRework}},
		{
			name:   "failed action released",
			action: state.ReviewActionRequest{Attempt: 1},
			want:   []tracker.IssueState{tracker.IssueInReview},
		},
		{
			name:   "action from an earlier round",
			action: state.ReviewActionRequest{Action: state.ReviewActionApprove, Round: -1},
			want:   []tracker.IssueState{tracker.IssueInReview},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReviewSequence(t)
			s.track()
			s.setOrder(func(o *state.OrderNode) { o.Delivery.ReviewAction = tt.action })
			s.apply(ingest.EventPRPublished, map[string]any{"order_id": deliveryOrderID, "pr_number": s.order().Delivery.PRNumber})
			got := plannedTransitions(t, s.effects)
			if len(got) != len(tt.want) || (len(got) == 1 && got[0] != tt.want[0]) {
				t.Fatalf("planned transitions = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestReviewCloseThenLatePublishPlansOnlyCancelled runs the order-4 sequence
// through the reducer: close requested, then the in-flight publish reports.
// The only transition planned for the order is Cancelled.
func TestReviewCloseThenLatePublishPlansOnlyCancelled(t *testing.T) {
	s := newReviewSequence(t)
	s.track()
	var planned []tracker.IssueState

	s.apply(ingest.EventReviewActionRequested, map[string]any{"order_id": deliveryOrderID, "action": "close", "round": 0})
	planned = append(planned, plannedTransitions(t, s.effects)...)
	s.apply(ingest.EventPRPublished, map[string]any{"order_id": deliveryOrderID, "pr_number": s.order().Delivery.PRNumber})
	planned = append(planned, plannedTransitions(t, s.effects)...)

	if len(planned) != 1 || planned[0] != tracker.IssueCancelled {
		t.Fatalf("planned transitions = %v, want only cancelled", planned)
	}
}

// TestRebaseAfterCloseKeepsOrderInReview covers the rebase path of the
// order-4 flap: a close queues Cancelled, then a same-round rebase used to
// queue leftReview's In Progress behind it and start a re-prove or resolve
// for an order being closed. Now the order stays in review with its stages
// as they were, no transition but Cancelled is planned, and pr_closed
// cancels it.
func TestRebaseAfterCloseKeepsOrderInReview(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "clean"
		if conflict {
			name = "conflict"
		}
		t.Run(name, func(t *testing.T) {
			s := newReviewSequence(t)
			s.track()
			var planned []tracker.IssueState
			collect := func() { planned = append(planned, plannedTransitions(t, s.effects)...) }

			s.apply(ingest.EventReviewActionRequested, map[string]any{"order_id": deliveryOrderID, "action": "close", "round": 0})
			collect()
			s.mainAdvanced("main2")
			collect()
			if conflict {
				s.conflicted("main2")
			} else {
				s.rebased("main2", "head-rebased")
			}
			collect()
			s.requireStatus(state.OrderInReview, 0)
			s.requireSyncPending(false)
			s.requireStages("execute:completed", "test-proof:completed")
			if got := s.order().Delivery.ReviewAction; got != (state.ReviewActionRequest{Action: state.ReviewActionClose}) {
				t.Fatalf("review action = %+v, want the close kept", got)
			}

			s.apply(ingest.EventPRClosed, map[string]any{"order_id": deliveryOrderID, "pr_number": s.order().Delivery.PRNumber})
			collect()
			s.requireStatus(state.OrderCancelled, 0)
			for _, to := range planned {
				if to != tracker.IssueCancelled {
					t.Fatalf("planned transitions = %v, want only cancelled", planned)
				}
			}
		})
	}
}

// TestLeavingReviewVoidsPendingAction checks that a rebase which sends an
// order back to work voids an approve or rework the poller has not applied
// yet, so the reviewer can act again in the next review.
func TestLeavingReviewVoidsPendingAction(t *testing.T) {
	for _, action := range []state.ReviewAction{state.ReviewActionApprove, state.ReviewActionRework} {
		for _, conflict := range []bool{false, true} {
			name := string(action) + " clean"
			if conflict {
				name = string(action) + " conflict"
			}
			t.Run(name, func(t *testing.T) {
				s := newReviewSequence(t)
				s.setOrder(func(o *state.OrderNode) {
					o.Delivery.ReviewAction = state.ReviewActionRequest{Action: action, Round: 0}
				})
				s.mainAdvanced("main2")
				if conflict {
					s.conflicted("main2")
				} else {
					s.rebased("main2", "head-rebased")
				}
				s.requireStatus(state.OrderActive, 0)

				got := s.order().Delivery.ReviewAction
				if want := (state.ReviewActionRequest{Round: 0, Attempt: 1}); got != want {
					t.Fatalf("review action = %+v, want %+v", got, want)
				}
			})
		}
	}
}
