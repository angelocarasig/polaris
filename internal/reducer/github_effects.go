package reducer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/tracker"
)

// Payloads of the GitHub effects. Each carries what its handler needs as it
// stood when the effect was planned, because handlers run off the loop's
// main goroutine and never read canonical state.

// OpenDraftPRPayload is the payload of an open_draft_pr effect: push the
// order branch and open its draft PR.
type OpenDraftPRPayload struct {
	OrderID    string           `json:"order_id"`
	Branch     string           `json:"branch"`
	Title      string           `json:"title"`
	TrackerKey string           `json:"tracker_key"`
	Workpad    delivery.Workpad `json:"workpad"`
}

// PushBranchPayload is the payload of a push_branch effect.
type PushBranchPayload struct {
	OrderID string `json:"order_id"`
	Branch  string `json:"branch"`
}

// PublishPRPayload is the payload of a publish_pr effect: push the order
// branch, write the PR body from the proof manifest and mark the PR ready.
type PublishPRPayload struct {
	OrderID     string            `json:"order_id"`
	Branch      string            `json:"branch"`
	Title       string            `json:"title"`
	Rationale   string            `json:"rationale"`
	Plan        []string          `json:"plan"`
	TrackerKey  string            `json:"tracker_key"`
	TrackerURL  string            `json:"tracker_url"`
	ReviewRound int               `json:"review_round"`
	StageStarts proof.StageStarts `json:"stage_starts"`
	// BaseSHA is the order's base commit, which main-side screenshots were
	// taken at.
	BaseSHA string `json:"base_sha"`
}

// GitHubClosePRPayload is the payload of a github_close_pr effect.
type GitHubClosePRPayload struct {
	OrderID  string `json:"order_id"`
	PRNumber int    `json:"pr_number"`
}

// GitHubPRCommentPayload is the payload of a github_pr_comment effect.
// It is the reviewer's rework comment for ReviewRound; its handler follows
// up with review_comment_posted.
type GitHubPRCommentPayload struct {
	OrderID     string `json:"order_id"`
	PRNumber    int    `json:"pr_number"`
	Body        string `json:"body"`
	ReviewRound int    `json:"review_round"`
}

// DeleteBranchPayload is the payload of a delete_branch effect: remove the
// order's worktree and its local and remote branch.
type DeleteBranchPayload struct {
	OrderID string `json:"order_id"`
	Branch  string `json:"branch"`
}

// trackerKey returns the order's tracker issue key, or "" without one.
func trackerKey(order state.OrderNode) string {
	if ref, ok := orderTrackerRef(order); ok {
		return ref.Key
	}
	return ""
}

// trackerURL is the order's tracker issue's web page, or "".
func trackerURL(order state.OrderNode) string {
	if ref, ok := orderTrackerRef(order); ok {
		return ref.URL
	}
	return ""
}

// pushStageCommit plans showing a new stage commit on GitHub: the draft PR
// opens after the first commit, and later commits are pushed to it. An
// order held off GitHub shows nothing there.
func (b *effectBatch) pushStageCommit(order state.OrderNode) error {
	if !HasOrderBranch(order) || order.Delivery.Offline() {
		return nil
	}
	if order.Delivery.PRNumber == 0 {
		return b.add(EffectOpenDraftPR, OpenDraftPRPayload{
			OrderID:    order.OrderID,
			Branch:     order.Delivery.Branch,
			Title:      order.Title,
			TrackerKey: trackerKey(order),
			Workpad:    orderWorkpad(order),
		})
	}
	return b.add(EffectPushBranch, PushBranchPayload{OrderID: order.OrderID, Branch: order.Delivery.Branch})
}

// publishPR plans publishing the order's PR for review.
func (b *effectBatch) publishPR(order state.OrderNode) error {
	starts := proof.StageStarts{}
	for _, stage := range order.Stages {
		if n := len(stage.Attempts); n > 0 {
			starts.Note(stage.TaskKey, stage.Attempts[n-1].StartedAt)
		}
	}
	return b.add(EffectPublishPR, PublishPRPayload{
		OrderID:     order.OrderID,
		Branch:      order.Delivery.Branch,
		Title:       order.Title,
		Rationale:   order.Rationale,
		Plan:        append([]string(nil), order.Plan...),
		TrackerKey:  trackerKey(order),
		TrackerURL:  trackerURL(order),
		ReviewRound: order.Delivery.ReviewRound,
		StageStarts: starts,
		BaseSHA:     order.Delivery.BaseSHA,
	})
}

// reviewReady plans the effects of an order entering review: the workpad,
// then publishing the PR. The issue moves to In Review only from publish's
// pr_published follow-up, so a reviewer can't approve an issue whose PR is
// still a draft, missing, or failed to publish. An order whose PR is held
// waits in review unpublished, with its issue left where it was, until the
// hold is released.
func (b *effectBatch) reviewReady(order state.OrderNode) error {
	if err := b.trackerWorkpad(order); err != nil {
		return fmt.Errorf("tracker workpad: %w", err)
	}
	if order.Delivery.HoldPR {
		return nil
	}
	if err := b.publishPR(order); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

// PRPublishedPayload is the payload of a pr_published event, publish_pr's
// follow-up. PRNumber is 0 when there was no GitHub to publish to; the PR
// fields then change nothing. ProofLinks are the uploaded proof's URLs; nil
// (the published body could not be read back) keeps the links recorded.
type PRPublishedPayload struct {
	OrderID    string             `json:"order_id"`
	PRNumber   int                `json:"pr_number"`
	PRURL      string             `json:"pr_url"`
	ProofLinks *[]state.ProofLink `json:"proof_links,omitempty"`
}

// reducePRPublished records a successful publish: the PR (if publish had to
// open it), that it is ready, and its proof links. It clears any earlier
// publish error, and moves the issue to In Review while the order is still
// in review and the reviewer has not acted in its round yet.
func reducePRPublished(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload PRPublishedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce pr_published: %w", err)
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok {
		return current, nil, nil
	}
	if payload.PRNumber > 0 && order.Delivery.PRNumber > 0 && !matchesPR(order, payload.PRNumber) {
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	d := order.Delivery
	opened := payload.PRNumber > 0 && d.PRNumber == 0
	if opened {
		d.PRNumber = payload.PRNumber
		d.PRURL = strings.TrimSpace(payload.PRURL)
	}
	if payload.PRNumber > 0 {
		d.PRDraft = false
	}
	linksChanged := false
	if payload.ProofLinks != nil {
		links := cleanProofLinks(*payload.ProofLinks)
		linksChanged = !slices.Equal(links, d.ProofLinks)
		d.ProofLinks = links
	}
	d.LastPublishError = ""
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	effects := newEffectBatch(event)
	if opened {
		if err := effects.trackerLink(order); err != nil {
			return current, nil, fmt.Errorf("reduce pr_published tracker link: %w", err)
		}
	}
	if opened || linksChanged {
		if err := effects.trackerWorkpad(order); err != nil {
			return current, nil, fmt.Errorf("reduce pr_published tracker workpad: %w", err)
		}
	}
	// A reviewer who already acted in this round moved the issue on (Merging,
	// Rework or Cancelled). An order's tracker effects run in ledger order, and
	// this transition would queue behind that action's, so it would undo it.
	if order.Status == state.OrderInReview && !d.ActionRequestedFor(d.ReviewRound) {
		if err := effects.trackerTransition(order, tracker.IssueInReview); err != nil {
			return current, nil, fmt.Errorf("reduce pr_published tracker transition: %w", err)
		}
	}
	return next, effects.effects, nil
}

// recordPublishFailure stores the error of a publish_pr that failed for
// good on its order, so the review UI can offer a retry.
func recordPublishFailure(current state.State, payload EffectFailedPayload) state.State {
	if !payload.RetryAt.IsZero() || payload.Type != EffectPublishPR {
		return current
	}
	order, ok := liveDeliveryOrder(current, payload.OrderID)
	if !ok {
		return current
	}
	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Delivery.LastPublishError = strings.TrimSpace(payload.Error)
	if order.Delivery.LastPublishError == "" {
		order.Delivery.LastPublishError = "publish failed"
	}
	next.Orders[order.OrderID] = order
	return next
}

// cleanProofLinks drops links without a URL. An empty result is nil, so it
// compares equal to an order that never had links.
func cleanProofLinks(links []state.ProofLink) []state.ProofLink {
	var out []state.ProofLink
	for _, link := range links {
		link.Title = strings.TrimSpace(link.Title)
		link.URL = strings.TrimSpace(link.URL)
		if link.URL != "" {
			out = append(out, link)
		}
	}
	return out
}

// closePR plans closing the order's PR, if it has one.
func (b *effectBatch) closePR(order state.OrderNode) error {
	if order.Delivery == nil || order.Delivery.PRNumber <= 0 {
		return nil
	}
	return b.add(EffectGitHubClosePR, GitHubClosePRPayload{OrderID: order.OrderID, PRNumber: order.Delivery.PRNumber})
}
