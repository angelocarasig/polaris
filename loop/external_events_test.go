package loop

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

var (
	extReviewAt = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	extBefore   = extReviewAt.Add(-time.Hour)
	extAfter    = extReviewAt.Add(time.Hour)
)

// extOrder is a tracked delivery order in review round 1 with ready PR #7.
func extOrder(mutate ...func(*state.OrderNode)) state.OrderNode {
	order := state.OrderNode{
		OrderID: "ENG-1",
		Status:  state.OrderInReview,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted},
			{StageIndex: 1, TaskKey: "test-proof", Skill: "test-proof", Kind: state.StageKindProof, Status: state.StageCompleted},
		},
		Delivery: &state.OrderDeliveryNode{
			Branch:            "polaris/ENG-1",
			BaseSHA:           "base",
			HeadSHA:           "head",
			PRNumber:          7,
			ReviewRound:       1,
			ReviewRequestedAt: extReviewAt,
			Tracker:           state.TrackerRef{Provider: trackerProviderLinear, ID: "uuid-1", Key: "ENG-1"},
		},
	}
	for _, m := range mutate {
		m(&order)
	}
	return order
}

func extIssue(s tracker.IssueState, changedAt time.Time) *tracker.Issue {
	return &tracker.Issue{Key: "ENG-1", ID: "uuid-1", State: s, StateChangedAt: changedAt}
}

func extPR(status github.PRStatus, draft bool) *github.PRState {
	return &github.PRState{Number: 7, State: status, Draft: draft, HeadSHA: "pr-head", MergeSHA: "merge-sha"}
}

func eventTypes(events []externalEvent) []ingest.EventType {
	out := []ingest.EventType{}
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

func TestExternalEventsMapping(t *testing.T) {
	approved := reducer.ReviewApprovedExternalPayload{OrderID: "ENG-1", ReviewRound: 1, HeadSHA: "head"}
	tests := []struct {
		name  string
		order state.OrderNode
		obs   ExternalObservation
		mode  state.RunMode
		want  []externalEvent
	}{
		{
			name:  "supervised: merging after review approves",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueMerging, extAfter)},
			mode:  state.RunModeSupervised,
			want:  []externalEvent{{Type: ingest.EventReviewApprovedExternal, Payload: approved}},
		},
		{
			name:  "supervised: stale merging is ignored",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueMerging, extBefore)},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "supervised: stale rework is ignored",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueRework, extBefore)},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "supervised: unknown change time never approves",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueMerging, time.Time{})},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "supervised: in review state waits",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueInReview, extAfter), PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "supervised: no tracker issue waits",
			order: extOrder(),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "manual: no tracker issue waits",
			order: extOrder(),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeManual,
		},
		{
			name:  "auto: approves without the tracker",
			order: extOrder(),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
			want:  []externalEvent{{Type: ingest.EventReviewApprovedExternal, Payload: approved}},
		},
		{
			name:  "auto: approves over a stale tracker state",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueInReview, extBefore)},
			mode:  state.RunModeAuto,
			want:  []externalEvent{{Type: ingest.EventReviewApprovedExternal, Payload: approved}},
		},
		{
			name:  "auto: approves after a conflict was resolved",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "conflict" }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
			want:  []externalEvent{{Type: ingest.EventReviewApprovedExternal, Payload: approved}},
		},
		{
			name:  "auto: ci_failed waits for a human",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "ci_failed" }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: unaddressed_comments waits for a human",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "unaddressed_comments" }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: unknown land error waits for a human",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "cook exited with status failed" }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: after ci_failed the issue still saying merging is stale",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "ci_failed" }),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueMerging, extBefore), PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: after ci_failed a fresh merging approves",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.LastLandError = "ci_failed" }),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueMerging, extAfter), PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
			want:  []externalEvent{{Type: ingest.EventReviewApprovedExternal, Payload: approved}},
		},
		{
			name:  "auto: a draft PR is not yet reviewable",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.PRDraft = true }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, true)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: no PR yet is not reviewable",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.PRNumber = 0 }),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueInReview, extBefore)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "auto: an active order is not approved",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderActive }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "merged PR in review completes",
			order: extOrder(),
			obs:   ExternalObservation{PR: extPR(github.PRStatusMerged, false), Issue: extIssue(tracker.IssueRework, extAfter)},
			mode:  state.RunModeSupervised,
			want: []externalEvent{{Type: ingest.EventPRMerged, Payload: reducer.PRMergedPayload{
				OrderID: "ENG-1", PRNumber: 7, MergeSHA: "merge-sha", HeadSHA: "pr-head",
			}}},
		},
		{
			name:  "merged PR while landing completes",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderLanding }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusMerged, false)},
			mode:  state.RunModeSupervised,
			want: []externalEvent{{Type: ingest.EventPRMerged, Payload: reducer.PRMergedPayload{
				OrderID: "ENG-1", PRNumber: 7, MergeSHA: "merge-sha", HeadSHA: "pr-head",
			}}},
		},
		{
			name:  "merged PR while active is ignored",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderActive }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusMerged, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "closed PR cancels an active order",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderActive }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusClosed, false)},
			mode:  state.RunModeSupervised,
			want:  []externalEvent{{Type: ingest.EventPRClosed, Payload: reducer.PRClosedPayload{OrderID: "ENG-1", PRNumber: 7}}},
		},
		{
			name:  "another PR's state is ignored",
			order: extOrder(),
			obs:   ExternalObservation{PR: &github.PRState{Number: 8, State: github.PRStatusClosed}},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "cancelled issue with a PR",
			order: extOrder(),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueCancelled, extBefore), PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
			want:  []externalEvent{{Type: ingest.EventIssueCancelledExternal, Payload: reducer.IssueCancelledExternalPayload{OrderID: "ENG-1"}}},
		},
		{
			name: "cancelled issue without a PR",
			order: extOrder(func(o *state.OrderNode) {
				o.Status = state.OrderActive
				o.Delivery.PRNumber = 0
			}),
			obs:  ExternalObservation{Issue: extIssue(tracker.IssueCancelled, extBefore)},
			mode: state.RunModeSupervised,
			want: []externalEvent{{Type: ingest.EventIssueCancelledExternal, Payload: reducer.IssueCancelledExternalPayload{OrderID: "ENG-1"}}},
		},
		{
			name:  "another issue's state is ignored",
			order: extOrder(),
			obs:   ExternalObservation{Issue: &tracker.Issue{Key: "ENG-2", State: tracker.IssueCancelled}},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "draft flag change is reported, draft only",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderActive; o.Delivery.PRDraft = true }),
			obs:   ExternalObservation{PR: &github.PRState{Number: 7, State: github.PRStatusOpen, Draft: false, HeadSHA: "remote-head"}},
			mode:  state.RunModeSupervised,
			want:  []externalEvent{{Type: ingest.EventPRUpdated, Payload: reducer.PRUpdatedPayload{OrderID: "ENG-1", PRNumber: 7, Draft: false}}},
		},
		{
			name: "draft flag seen before the order last changed is stale",
			order: extOrder(func(o *state.OrderNode) {
				o.Status = state.OrderActive
				o.UpdatedAt = extAfter
			}),
			obs:  ExternalObservation{PR: extPR(github.PRStatusOpen, true), ObservedAt: extAfter.Add(-time.Second)},
			mode: state.RunModeSupervised,
		},
		{
			name: "draft flag seen after the order last changed is reported",
			order: extOrder(func(o *state.OrderNode) {
				o.Status = state.OrderActive
				o.UpdatedAt = extAfter
			}),
			obs:  ExternalObservation{PR: extPR(github.PRStatusOpen, true), ObservedAt: extAfter},
			mode: state.RunModeSupervised,
			want: []externalEvent{{Type: ingest.EventPRUpdated, Payload: reducer.PRUpdatedPayload{OrderID: "ENG-1", PRNumber: 7, Draft: true}}},
		},
		{
			name:  "unchanged draft flag reports nothing",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderActive }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeSupervised,
		},
		{
			name:  "auto: PR marked ready then approved in one poll",
			order: extOrder(func(o *state.OrderNode) { o.Delivery.PRDraft = true }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusOpen, false)},
			mode:  state.RunModeAuto,
			want: []externalEvent{
				{Type: ingest.EventPRUpdated, Payload: reducer.PRUpdatedPayload{OrderID: "ENG-1", PRNumber: 7, Draft: false}},
				{Type: ingest.EventReviewApprovedExternal, Payload: approved},
			},
		},
		{
			name:  "terminal order is ignored",
			order: extOrder(func(o *state.OrderNode) { o.Status = state.OrderCompleted }),
			obs:   ExternalObservation{PR: extPR(github.PRStatusClosed, false)},
			mode:  state.RunModeAuto,
		},
		{
			name:  "order without delivery is ignored",
			order: extOrder(func(o *state.OrderNode) { o.Delivery = nil }),
			obs:   ExternalObservation{Issue: extIssue(tracker.IssueCancelled, extAfter)},
			mode:  state.RunModeAuto,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := externalEvents(tt.order, tt.obs, tt.mode)
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("events = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestExternalEventsReworkCarriesFilteredFeedback(t *testing.T) {
	obs := ExternalObservation{
		Issue: extIssue(tracker.IssueRework, extAfter),
		Feedback: []ReviewFeedback{
			{Author: "ana", Body: "old note from round 0", CreatedAt: extBefore},
			{Author: "ana", Body: "rename   the\nflag", CreatedAt: extReviewAt.Add(2 * time.Minute)},
			{Author: "ana", Body: "## Proof\n<!-- polaris:pr-body -->", CreatedAt: extReviewAt.Add(3 * time.Minute)},
			{Author: "ana", Body: "add a test", Path: "main.go", Line: 12, CreatedAt: extReviewAt.Add(time.Minute)},
			{Author: "ana", Body: "   ", CreatedAt: extReviewAt.Add(4 * time.Minute)},
			{Author: "ana", Body: "exactly at the request time", CreatedAt: extReviewAt},
		},
	}
	got := externalEvents(extOrder(), obs, state.RunModeSupervised)
	want := []externalEvent{{Type: ingest.EventReviewReworkExternal, Payload: reducer.ReviewReworkExternalPayload{
		OrderID:         "ENG-1",
		ReviewRound:     1,
		HeadSHA:         "head",
		FeedbackSummary: "@ana main.go:12: add a test; @ana rename the flag",
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
}

func TestFeedbackSummary(t *testing.T) {
	t.Run("nothing new", func(t *testing.T) {
		got := feedbackSummary([]ReviewFeedback{{Body: "old", CreatedAt: extBefore}}, extReviewAt)
		if got != noFeedbackSummary {
			t.Fatalf("summary = %q, want %q", got, noFeedbackSummary)
		}
	})
	t.Run("capped at 700 runes", func(t *testing.T) {
		long := strings.Repeat("é", 2000)
		got := feedbackSummary([]ReviewFeedback{{Body: long, CreatedAt: extAfter}}, extReviewAt)
		if n := utf8.RuneCountInString(got); n != feedbackSummaryMaxRunes {
			t.Fatalf("summary is %d runes, want %d", n, feedbackSummaryMaxRunes)
		}
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("summary %q does not end with an ellipsis", got[len(got)-10:])
		}
	})
}

func TestPRFeedbackCollectsCommentsReviewsAndLines(t *testing.T) {
	pr := github.PRState{
		Comments: []github.Comment{{Author: "a", Body: "comment", CreatedAt: extAfter}},
		Reviews:  []github.Review{{Author: "b", Body: "review", SubmittedAt: extAfter}},
	}
	lines := []github.LineComment{{Author: "c", Body: "line", Path: "x.go", Line: 3, CreatedAt: extAfter}}
	got := prFeedback(pr, lines)
	want := []ReviewFeedback{
		{Author: "a", Body: "comment", CreatedAt: extAfter},
		{Author: "b", Body: "review", CreatedAt: extAfter},
		{Author: "c", Body: "line", Path: "x.go", Line: 3, CreatedAt: extAfter},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("feedback = %+v, want %+v", got, want)
	}
}

// TestExternalEventsDuplicateObservationAppliesOnce applies each mapped event
// through the reducer, then maps the same observation again: the second
// round must change nothing.
func TestExternalEventsDuplicateObservationAppliesOnce(t *testing.T) {
	tests := []struct {
		name  string
		order state.OrderNode
		obs   ExternalObservation
		mode  state.RunMode
		want  state.OrderLifecycleStatus
	}{
		{"approve", extOrder(), ExternalObservation{Issue: extIssue(tracker.IssueMerging, extAfter)}, state.RunModeSupervised, state.OrderLanding},
		{"auto approve", extOrder(), ExternalObservation{PR: extPR(github.PRStatusOpen, false)}, state.RunModeAuto, state.OrderLanding},
		{"rework", extOrder(), ExternalObservation{Issue: extIssue(tracker.IssueRework, extAfter)}, state.RunModeSupervised, state.OrderActive},
		{"merged", extOrder(), ExternalObservation{PR: extPR(github.PRStatusMerged, false)}, state.RunModeSupervised, state.OrderCompleted},
		{"closed", extOrder(), ExternalObservation{PR: extPR(github.PRStatusClosed, false)}, state.RunModeSupervised, state.OrderCancelled},
		{"cancelled", extOrder(), ExternalObservation{Issue: extIssue(tracker.IssueCancelled, extAfter)}, state.RunModeSupervised, state.OrderCancelled},
		{
			"draft", extOrder(func(o *state.OrderNode) { o.Delivery.PRDraft = true }),
			ExternalObservation{PR: extPR(github.PRStatusOpen, false)}, state.RunModeSupervised, state.OrderInReview,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current := state.State{Orders: map[string]state.OrderNode{tt.order.OrderID: tt.order}, Mode: tt.mode}
			current, applied := reduceExternal(t, current, tt.obs, 1)
			if applied == 0 {
				t.Fatal("first observation applied nothing")
			}
			if got := current.Orders[tt.order.OrderID].Status; got != tt.want {
				t.Fatalf("status = %q, want %q", got, tt.want)
			}
			before := current.Clone()
			current, applied = reduceExternal(t, current, tt.obs, 100)
			if applied != 0 || !reflect.DeepEqual(current, before) {
				t.Fatalf("repeated observation applied %d events", applied)
			}
		})
	}
}

// reduceExternal maps obs against current and applies the events through
// the reducer, returning the new state and how many events changed it.
func reduceExternal(t *testing.T, current state.State, obs ExternalObservation, firstID ingest.EventID) (state.State, int) {
	t.Helper()
	applied := 0
	order := current.Orders["ENG-1"]
	for i, ev := range externalEvents(order, obs, current.Mode) {
		raw, err := json.Marshal(ev.Payload)
		if err != nil {
			t.Fatal(err)
		}
		before := current.LastEventID
		next, _, err := reducer.Reduce(current, ingest.StateEvent{
			ID:        firstID + ingest.EventID(i),
			Source:    string(ingest.SourceInternal),
			Type:      string(ev.Type),
			Timestamp: extAfter.Add(time.Duration(firstID+ingest.EventID(i)) * time.Second),
			Payload:   raw,
		})
		if err != nil {
			t.Fatalf("reduce %s: %v", ev.Type, err)
		}
		if err := next.Validate(); err != nil {
			t.Fatalf("validate after %s: %v", ev.Type, err)
		}
		if next.LastEventID != before {
			applied++
		}
		current = next
	}
	return current, applied
}
