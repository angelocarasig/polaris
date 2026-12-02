package snapshot

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/tracker"
)

// readBacklog returns the mise.json backlog, keyless entries dropped. A
// missing or unreadable mise.json gives no backlog, so issue views fall
// back to canonical state.
func readBacklog(runtimeDir string) []tracker.Issue {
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
	issues := make([]tracker.Issue, 0, len(brief.Backlog))
	for _, issue := range brief.Backlog {
		if issue.Key != "" {
			issues = append(issues, issue)
		}
	}
	return issues
}

// indexBacklog maps each backlog issue by its key.
func indexBacklog(issues []tracker.Issue) map[string]tracker.Issue {
	index := make(map[string]tracker.Issue, len(issues))
	for _, issue := range issues {
		index[issue.Key] = issue
	}
	return index
}

// unorderedBacklog lists the backlog issues no order delivers, in backlog
// order. An order delivers an issue when its tracker key, or its ID for an
// order with no tracker ref, is the issue's key. A cancelled order delivers
// nothing, so an issue the tracker still lists after its order was
// cancelled is back in the backlog.
func unorderedBacklog(issues []tracker.Issue, orders []projection.OrderProjection) []IssueView {
	ordered := make(map[string]bool, len(orders))
	for _, order := range orders {
		if state.OrderLifecycleStatus(order.Status) == state.OrderCancelled {
			continue
		}
		ordered[order.ID] = true
		if order.Delivery != nil && order.Delivery.Tracker.Key != "" {
			ordered[order.Delivery.Tracker.Key] = true
		}
	}
	views := make([]IssueView, 0, len(issues))
	for _, issue := range issues {
		if !ordered[issue.Key] {
			views = append(views, trackerIssueView(issue))
		}
	}
	return views
}

// trackerIssueView is the view of a backlog issue.
func trackerIssueView(issue tracker.Issue) IssueView {
	return IssueView{
		Key:       issue.Key,
		Title:     issue.Title,
		State:     string(issue.State),
		URL:       issue.URL,
		Labels:    slices.Clone(issue.Labels),
		BlockedBy: slices.Clone(issue.BlockedBy),
		Priority:  issue.Priority,
	}
}

// orderCompletedAt is when a finished order ended: the latest end among its
// stages. It is zero for an open order.
func orderCompletedAt(order projection.OrderProjection) time.Time {
	if !state.OrderLifecycleStatus(order.Status).IsTerminal() {
		return time.Time{}
	}
	var latest time.Time
	for _, stage := range order.Stages {
		if stage.CompletedAt.After(latest) {
			latest = stage.CompletedAt
		}
	}
	return latest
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
		HoldPR:           d.HoldPR,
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
		view := trackerIssueView(issue)
		view.Provider = d.Tracker.Provider
		if d.Tracker.URL != "" {
			view.URL = d.Tracker.URL
		}
		return &view
	}
	if d.Tracker.Key == "" {
		return nil
	}
	return &IssueView{
		Key:      d.Tracker.Key,
		Title:    orderTitle,
		State:    d.LastExternalState,
		URL:      d.Tracker.URL,
		Provider: d.Tracker.Provider,
	}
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
			AgentID:    item.AgentID,
			SessionID:  item.SessionID,
			Meta:       item.Meta,
			Stale:      stale.isStale(runtimeDir, item.Kind, item.SHA, headSHA),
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
