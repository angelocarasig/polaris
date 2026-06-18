package snapshot

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/tracker"
)

// backlogIssues indexes the mise.json backlog by issue key. A missing or
// unreadable mise.json gives an empty index, so issue views fall back to
// canonical state.
func backlogIssues(runtimeDir string) map[string]tracker.Issue {
	data, err := os.ReadFile(filepath.Join(runtimeDir, "mise.json"))
	if err != nil {
		return nil
	}
	var brief struct {
		Backlog []tracker.Issue `json:"backlog"`
	}
	if json.Unmarshal(data, &brief) != nil {
		return nil
	}
	issues := make(map[string]tracker.Issue, len(brief.Backlog))
	for _, issue := range brief.Backlog {
		if issue.Key != "" {
			issues[issue.Key] = issue
		}
	}
	return issues
}

// buildDelivery returns the review view of an order's delivery state, or nil
// for an order not delivered as a PR. Proof comes from the order's manifest
// under runtimeDir; staleness is checked with git in runtimeDir, which lies
// inside the project repository and so shares the order branch's objects.
func buildDelivery(
	runtimeDir string,
	order projection.OrderProjection,
	backlog map[string]tracker.Issue,
	stale *staleChecker,
) *DeliveryView {
	d := order.Delivery
	if d == nil {
		return nil
	}
	orderID := order.ID
	view := &DeliveryView{
		Branch:           d.Branch,
		BaseSHA:          d.BaseSHA,
		HeadSHA:          d.HeadSHA,
		Issue:            issueView(orderID, order.Title, d, backlog),
		ReviewRound:      d.ReviewRound,
		LastLandError:    d.LastLandError,
		LastPublishError: d.LastPublishError,
		Proof:            proofViews(runtimeDir, orderID, d.HeadSHA, latestStageStarts(order.Stages), stale),
	}
	if order.Status == string(state.OrderInReview) {
		if d.ActionRequestedFor(d.ReviewRound) {
			view.ReviewAction = string(d.ReviewAction.Action)
		}
		view.ReviewActionError = d.LastReviewActionError
	}
	if d.PRNumber > 0 {
		view.PR = &PullRequestView{Number: d.PRNumber, URL: d.PRURL, Draft: d.PRDraft}
	}
	return view
}

// issueView matches the order to its mise.json backlog entry by tracker key,
// or by order ID when the order has no tracker ref. Without a backlog entry
// it falls back to the order title and the last tracker state observed.
func issueView(orderID, orderTitle string, d *state.OrderDeliveryNode, backlog map[string]tracker.Issue) *IssueView {
	key := d.Tracker.Key
	if key == "" {
		key = orderID
	}
	if issue, ok := backlog[key]; ok {
		view := &IssueView{Key: key, Title: issue.Title, State: string(issue.State), URL: d.Tracker.URL}
		if view.URL == "" {
			view.URL = issue.URL
		}
		return view
	}
	if d.Tracker.Key == "" {
		return nil
	}
	return &IssueView{Key: d.Tracker.Key, Title: orderTitle, State: d.LastExternalState, URL: d.Tracker.URL}
}

// proofViews reads the order's proof manifest and marks each item stale or
// superseded. An unreadable manifest shows as no proof.
func proofViews(runtimeDir, orderID, headSHA string, stageStarts proof.StageStarts, stale *staleChecker) []ProofView {
	dir, err := paths.Layout{State: runtimeDir}.ProofState(orderID)
	if err != nil {
		return []ProofView{}
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return []ProofView{}
	}
	superseded := proof.Superseded(manifest.Items, stageStarts)
	views := make([]ProofView, 0, len(manifest.Items))
	for i, item := range manifest.Items {
		views = append(views, ProofView{
			ID:         item.ID,
			Kind:       string(item.Kind),
			Title:      item.Title,
			Caption:    item.Caption,
			URL:        proofURL(orderID, item.File),
			SHA:        item.SHA,
			Stage:      item.Stage,
			Meta:       item.Meta,
			Stale:      stale.isStale(runtimeDir, item.SHA, headSHA),
			Superseded: superseded[i],
		})
	}
	return views
}

// latestStageStarts maps each stage's task key to the start of its latest
// attempt.
func latestStageStarts(stages []projection.StageProjection) proof.StageStarts {
	starts := make(proof.StageStarts, len(stages))
	for _, stage := range stages {
		starts.Note(stage.TaskKey, stage.StartedAt)
	}
	return starts
}

// proofURL is the route that serves an order's proof file.
func proofURL(orderID, file string) string {
	return "/api/proof/" + url.PathEscape(orderID) + "/" + url.PathEscape(file)
}
