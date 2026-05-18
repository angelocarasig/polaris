package snapshot

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"time"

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
		Branch:        d.Branch,
		BaseSHA:       d.BaseSHA,
		HeadSHA:       d.HeadSHA,
		Issue:         issueView(orderID, order.Title, d, backlog),
		ReviewRound:   d.ReviewRound,
		LastLandError: d.LastLandError,
		Proof:         proofViews(runtimeDir, orderID, d.HeadSHA, latestStageStarts(order.Stages), stale),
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
func proofViews(runtimeDir, orderID, headSHA string, stageStarts map[string]time.Time, stale *staleChecker) []ProofView {
	dir, err := paths.Layout{State: runtimeDir}.ProofState(orderID)
	if err != nil {
		return []ProofView{}
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return []ProofView{}
	}
	views := make([]ProofView, 0, len(manifest.Items))
	created := make([]time.Time, 0, len(manifest.Items))
	for _, item := range manifest.Items {
		created = append(created, item.CreatedAt)
		views = append(views, ProofView{
			ID:      item.ID,
			Kind:    string(item.Kind),
			Title:   item.Title,
			Caption: item.Caption,
			URL:     proofURL(orderID, item.File),
			SHA:     item.SHA,
			Stage:   item.Stage,
			Meta:    item.Meta,
			Stale:   stale.isStale(runtimeDir, item.SHA, headSHA),
		})
	}
	markSuperseded(views, created, stageStarts)
	return views
}

// latestStageStarts maps each stage's task key to the start of its latest
// attempt. A task key used by several stages (a proof stage cloned into a
// later review round) keeps the latest start.
func latestStageStarts(stages []projection.StageProjection) map[string]time.Time {
	starts := make(map[string]time.Time, len(stages))
	for _, stage := range stages {
		if stage.TaskKey == "" || stage.StartedAt.IsZero() {
			continue
		}
		if stage.StartedAt.After(starts[stage.TaskKey]) {
			starts[stage.TaskKey] = stage.StartedAt
		}
	}
	return starts
}

// proofURL is the route that serves an order's proof file.
func proofURL(orderID, file string) string {
	return "/api/proof/" + url.PathEscape(orderID) + "/" + url.PathEscape(file)
}

// markSuperseded marks every item that a later run of the same stage
// replaced. created[i] is items[i]'s registration time, and stageStarts maps
// a stage's task key to the start of its latest attempt. One run can hold
// several items, such as the screenshots of a single verify-ios stage, so
// items are superseded by runs, never by their siblings:
//
//   - Items of one (kind, stage) are grouped by the SHA they were registered
//     at, since a rerun usually follows a new commit (a revise stage or a
//     rebase). Only the newest item's SHA group is current.
//   - A rerun at the same SHA (a retry, a revise with nothing to commit, a
//     no-op rebase) is caught by time: an item registered before its stage's
//     latest attempt started is superseded, but only once that attempt has
//     registered an item of the same kind. Until then a running retry would
//     leave the stage with no current proof.
func markSuperseded(items []ProofView, created []time.Time, stageStarts map[string]time.Time) {
	type group struct{ kind, stage string }
	latestSHA := make(map[group]string, len(items))
	rerun := make(map[group]bool, len(items))
	for i, item := range items {
		g := group{item.Kind, item.Stage}
		latestSHA[g] = item.SHA
		if start, ok := stageStarts[item.Stage]; ok && !created[i].Before(start) {
			rerun[g] = true
		}
	}
	for i := range items {
		g := group{items[i].Kind, items[i].Stage}
		start, ok := stageStarts[items[i].Stage]
		replacedByRerun := ok && rerun[g] && created[i].Before(start)
		items[i].Superseded = items[i].SHA != latestSHA[g] || replacedByRerun
	}
}
