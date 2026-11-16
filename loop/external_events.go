package loop

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// ExternalObservation is one poll's view of an order's tracker issue and PR.
// Issue and PR are nil when the poll did not read them.
type ExternalObservation struct {
	OrderID string
	Issue   *tracker.Issue
	PR      *github.PRState
	// Feedback is every PR comment, review body and line comment the poll
	// read, unfiltered: externalEvents keeps the ones newer than the
	// order's ReviewRequestedAt at the time it applies them.
	Feedback   []ReviewFeedback
	ObservedAt time.Time
}

// ReviewFeedback is one piece of reviewer text on a PR.
type ReviewFeedback struct {
	Author    string
	Body      string
	Path      string // set for line comments
	Line      int    // set for line comments on a current line
	CreatedAt time.Time
}

// externalEvent is a reducer event the poller derived from an observation.
type externalEvent struct {
	Type    ingest.EventType
	Payload any
}

const (
	// polarisMarkerPrefix starts every marker Polaris writes into PR text.
	// The PR author and Polaris share an account, so text carrying it is
	// Polaris's own and never reviewer feedback.
	polarisMarkerPrefix = "<!-- polaris"
	// feedbackSummaryMaxRunes caps the rework summary, so the revise
	// stage's whole extra_prompt stays within 1000 runes. The revise skill
	// re-reads the full comments from GitHub.
	feedbackSummaryMaxRunes = 700
	// noFeedbackSummary is the rework summary when the reviewer left no
	// new PR text.
	noFeedbackSummary = "no new PR comments"
)

// externalEvents maps an observation of order to the reducer events it
// implies under runMode. It is pure: the reducer's own state checks drop
// any event that no longer applies, so a repeated observation changes
// nothing.
//
// A merged or closed PR, a cancelled issue, and an issue done while the
// order is in review with no PR end the order and decide alone. Otherwise a draft flag change is reported, and an order in review
// may be approved or sent back for rework.
func externalEvents(order state.OrderNode, obs ExternalObservation, runMode state.RunMode) []externalEvent {
	delivery := order.Delivery
	if delivery == nil || order.Status.IsTerminal() {
		return nil
	}

	pr := observedPR(delivery, obs.PR)
	if pr != nil {
		switch pr.State {
		case github.PRStatusMerged:
			// An active order is still producing commits; the reducer
			// ignores the merge until the order is in review or landing.
			if order.Status != state.OrderInReview && order.Status != state.OrderLanding {
				return nil
			}
			return []externalEvent{{Type: ingest.EventPRMerged, Payload: reducer.PRMergedPayload{
				OrderID: order.OrderID, PRNumber: pr.Number, MergeSHA: pr.MergeSHA, HeadSHA: pr.HeadSHA,
			}}}
		case github.PRStatusClosed:
			return []externalEvent{{Type: ingest.EventPRClosed, Payload: reducer.PRClosedPayload{
				OrderID: order.OrderID, PRNumber: pr.Number,
			}}}
		}
	}

	issue := observedIssue(delivery, obs.Issue)
	if issue != nil && issue.State == tracker.IssueCancelled {
		return []externalEvent{{Type: ingest.EventIssueCancelledExternal, Payload: reducer.IssueCancelledExternalPayload{
			OrderID: order.OrderID,
		}}}
	}
	// With no PR to merge, an issue marked done is the only way an order
	// in review finishes, as a held order's does.
	if issue != nil && issue.State == tracker.IssueDone && order.Status == state.OrderInReview && delivery.PRNumber <= 0 {
		return []externalEvent{{Type: ingest.EventIssueDoneExternal, Payload: reducer.IssueDoneExternalPayload{
			OrderID: order.OrderID,
		}}}
	}

	var events []externalEvent
	draft := delivery.PRDraft
	// An observation queued before the order last changed may predate a
	// draft flip Polaris made itself (publish_pr's pr_published follow-up),
	// so it must not flip the flag back. Delivery has no PR-specific change
	// time, so the order's UpdatedAt stands in: at worst a real flip waits
	// for the next poll.
	if pr != nil && pr.Draft != delivery.PRDraft && !obs.ObservedAt.Before(order.UpdatedAt) {
		draft = pr.Draft
		// Draft only: HeadSHA is owned by local events.
		events = append(events, externalEvent{Type: ingest.EventPRUpdated, Payload: reducer.PRUpdatedPayload{
			OrderID: order.OrderID, PRNumber: pr.Number, Draft: pr.Draft,
		}})
	}
	if order.Status == state.OrderInReview {
		if decision, ok := reviewDecision(order, issue, draft, obs.Feedback, runMode); ok {
			events = append(events, decision)
		}
	}
	return events
}

// reviewDecision returns the approval or rework for an order in review,
// if any. Auto mode approves a published PR unless a land failure other
// than a conflict reopened the round: that round waits for a human, so a
// failing CI can't loop. Otherwise the tracker decides, but only with a
// state entered after review was requested; an older Merging or Rework
// belongs to an earlier round.
func reviewDecision(order state.OrderNode, issue *tracker.Issue, draft bool, feedback []ReviewFeedback, runMode state.RunMode) (externalEvent, bool) {
	delivery := order.Delivery
	approve := externalEvent{Type: ingest.EventReviewApprovedExternal, Payload: reducer.ReviewApprovedExternalPayload{
		OrderID: order.OrderID, ReviewRound: delivery.ReviewRound, HeadSHA: delivery.HeadSHA,
	}}
	if (mode.ModeGate{}).CanAutoApprove(runMode) && autoApprovable(delivery) && delivery.PRNumber > 0 && !draft {
		return approve, true
	}
	if issue == nil || !issue.StateChangedAt.After(delivery.ReviewRequestedAt) {
		return externalEvent{}, false
	}
	switch issue.State {
	case tracker.IssueMerging:
		return approve, true
	case tracker.IssueRework:
		return externalEvent{Type: ingest.EventReviewReworkExternal, Payload: reducer.ReviewReworkExternalPayload{
			OrderID:         order.OrderID,
			ReviewRound:     delivery.ReviewRound,
			HeadSHA:         delivery.HeadSHA,
			FeedbackSummary: feedbackSummary(feedback, delivery.ReviewRequestedAt),
		}}, true
	}
	return externalEvent{}, false
}

// autoApprovable reports whether the order's last land failure, if any,
// lets auto mode approve it. A conflict was fixed by resolve and fresh
// proof; any other failure needs a human.
func autoApprovable(delivery *state.OrderDeliveryNode) bool {
	return delivery.LastLandError == "" || delivery.LastLandError == "conflict"
}

// observedPR returns the observed PR when it is the order's own.
func observedPR(delivery *state.OrderDeliveryNode, pr *github.PRState) *github.PRState {
	if pr == nil || delivery.PRNumber <= 0 || pr.Number != delivery.PRNumber {
		return nil
	}
	return pr
}

// observedIssue returns the observed issue when it is the order's own.
func observedIssue(delivery *state.OrderDeliveryNode, issue *tracker.Issue) *tracker.Issue {
	if issue == nil || delivery.Tracker.Key == "" || issue.Key != delivery.Tracker.Key {
		return nil
	}
	return issue
}

// prFeedback collects the reviewer text in a PR view: conversation
// comments and review bodies. Line comments come from a separate call.
func prFeedback(pr github.PRState, lines []github.LineComment) []ReviewFeedback {
	feedback := make([]ReviewFeedback, 0, len(pr.Comments)+len(pr.Reviews)+len(lines))
	for _, c := range pr.Comments {
		feedback = append(feedback, ReviewFeedback{Author: c.Author, Body: c.Body, CreatedAt: c.CreatedAt})
	}
	for _, r := range pr.Reviews {
		feedback = append(feedback, ReviewFeedback{Author: r.Author, Body: r.Body, CreatedAt: r.SubmittedAt})
	}
	for _, c := range lines {
		feedback = append(feedback, ReviewFeedback{Author: c.Author, Body: c.Body, Path: c.Path, Line: c.Line, CreatedAt: c.CreatedAt})
	}
	return feedback
}

// feedbackSummary summarises the feedback created after since, oldest
// first, leaving out Polaris's own marked text. The result is at most
// feedbackSummaryMaxRunes runes.
func feedbackSummary(feedback []ReviewFeedback, since time.Time) string {
	kept := make([]ReviewFeedback, 0, len(feedback))
	for _, item := range feedback {
		if !item.CreatedAt.After(since) || strings.Contains(item.Body, polarisMarkerPrefix) {
			continue
		}
		if strings.TrimSpace(item.Body) == "" {
			continue
		}
		kept = append(kept, item)
	}
	if len(kept) == 0 {
		return noFeedbackSummary
	}
	slices.SortStableFunc(kept, func(a, b ReviewFeedback) int { return a.CreatedAt.Compare(b.CreatedAt) })

	parts := make([]string, 0, len(kept))
	for _, item := range kept {
		parts = append(parts, feedbackLine(item))
	}
	return truncateRunes(strings.Join(parts, "; "), feedbackSummaryMaxRunes)
}

// feedbackLine renders one item on a single line: "@author path:line: body".
func feedbackLine(item ReviewFeedback) string {
	var b strings.Builder
	if author := strings.TrimSpace(item.Author); author != "" {
		b.WriteString("@" + author + " ")
	}
	if path := strings.TrimSpace(item.Path); path != "" {
		b.WriteString(path)
		if item.Line > 0 {
			fmt.Fprintf(&b, ":%d", item.Line)
		}
		b.WriteString(": ")
	}
	b.WriteString(strings.Join(strings.Fields(item.Body), " "))
	return b.String()
}

// truncateRunes cuts s to at most limit runes, ending with an ellipsis when
// it cuts.
func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max(limit-1, 0)])) + "…"
}
