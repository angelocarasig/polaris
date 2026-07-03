package linear

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/tracker"
)

// pageSize is how many issues one request asks for.
const pageSize = 50

// Options choose which Linear issues are Polaris's.
type Options struct {
	// Team is a team key, e.g. "ENG". Exactly one of Team and Project is set.
	Team string
	// Project is a project slug ID.
	Project string
	// Label opts an issue in, matched case-insensitively.
	Label string
	// EligibleStates are the Linear state names ListEligible reads from.
	EligibleStates []string
	// States maps normalized states to this workspace's Linear state names,
	// ahead of the conventional names.
	States map[string]string
	// Logger receives the tracker's notices; nil means slog.Default().
	Logger *slog.Logger
}

// Tracker is the Linear tracker. Keys are Linear identifiers ("ENG-12"); IDs
// are Linear's issue UUIDs.
type Tracker struct {
	client *Client
	opts   Options

	// statesMu guards teamStates, each team's workflow states, read once
	// per team for transitions.
	statesMu   sync.Mutex
	teamStates map[string][]workflowState

	// create is where Create files issues, resolved once.
	create createTargetCache
}

var _ tracker.Tracker = (*Tracker)(nil)

// New returns the Linear tracker reading through client.
func New(client *Client, opts Options) *Tracker {
	return &Tracker{client: client, opts: opts}
}

// issueFields is the issue selection shared by every issue query.
// inverseRelations are the relations other issues hold to this one; a
// "blocks" relation there means its issue blocks this one. stateHistory
// spans run oldest to newest, so last: 1 is the span the issue is in now.
const issueFields = `
      id
      identifier
      title
      description
      url
      priority
      state { id name type }
      stateHistory(last: 1) { nodes { startedAt endedAt stateId } }
      labels { nodes { name } }
      inverseRelations { nodes { type issue { identifier state { type } } } }`

const issuesQuery = `query PolarisIssues($filter: IssueFilter!, $first: Int!, $after: String) {
  issues(first: $first, after: $after, filter: $filter) {
    nodes {` + issueFields + `
    }
    pageInfo { hasNextPage endCursor }
  }
}`

const workflowStatesQuery = `query PolarisWorkflowStates($filter: WorkflowStateFilter) {
  workflowStates(first: 250, filter: $filter) {
    nodes { id name type position }
  }
}`

type issuesData struct {
	Issues struct {
		Nodes    []issueNode `json:"nodes"`
		PageInfo struct {
			HasNextPage bool   `json:"hasNextPage"`
			EndCursor   string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"issues"`
}

type issueNode struct {
	ID           string        `json:"id"`
	Identifier   string        `json:"identifier"`
	Title        string        `json:"title"`
	Description  string        `json:"description"`
	URL          string        `json:"url"`
	Priority     float64       `json:"priority"`
	State        workflowState `json:"state"`
	StateHistory struct {
		Nodes []stateSpan `json:"nodes"`
	} `json:"stateHistory"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	InverseRelations struct {
		Nodes []struct {
			Type  string `json:"type"`
			Issue struct {
				Identifier string `json:"identifier"`
				State      struct {
					Type string `json:"type"`
				} `json:"state"`
			} `json:"issue"`
		} `json:"nodes"`
	} `json:"inverseRelations"`
}

// stateSpan is one IssueStateSpan: an interval the issue spent in a state.
// EndedAt is nil for the span the issue is still in.
type stateSpan struct {
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
	StateID   string     `json:"stateId"`
}

// stateChangedAt returns when the issue entered its current state: the
// start of the open span for that state, or the zero time when Linear
// reports no such span.
func (n issueNode) stateChangedAt() time.Time {
	spans := n.StateHistory.Nodes
	if len(spans) == 0 {
		return time.Time{}
	}
	current := spans[len(spans)-1]
	if current.EndedAt != nil || current.StateID != n.State.ID {
		return time.Time{}
	}
	return current.StartedAt
}

type workflowState struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Position float64 `json:"position"`
}

type workflowStatesData struct {
	WorkflowStates struct {
		Nodes []workflowState `json:"nodes"`
	} `json:"workflowStates"`
}

// ListEligible returns the labelled issues of the team or project in an
// eligible state that no open issue blocks.
func (t *Tracker) ListEligible(ctx context.Context) ([]tracker.Issue, error) {
	filter := map[string]any{
		"labels": map[string]any{"some": map[string]any{"name": map[string]any{"eqIgnoreCase": t.opts.Label}}},
		"state":  map[string]any{"name": map[string]any{"in": t.opts.EligibleStates}},
	}
	if t.opts.Team != "" {
		filter["team"] = map[string]any{"key": map[string]any{"eq": t.opts.Team}}
	}
	if t.opts.Project != "" {
		filter["project"] = map[string]any{"slugId": map[string]any{"eq": t.opts.Project}}
	}
	issues, err := t.queryIssues(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list linear issues: %w", err)
	}
	eligible := issues[:0]
	for _, issue := range issues {
		if len(issue.BlockedBy) == 0 && !issue.State.Terminal() {
			eligible = append(eligible, issue)
		}
	}
	return eligible, nil
}

// Get returns the issues with the given identifiers, in any state and
// whatever their labels.
func (t *Tracker) Get(ctx context.Context, keys []string) ([]tracker.Issue, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	issues, err := t.queryIssues(ctx, map[string]any{"id": map[string]any{"in": keys}})
	if err != nil {
		return nil, fmt.Errorf("get linear issues: %w", err)
	}
	return issues, nil
}

// MissingApprovalStates returns the approval states (merging, rework) with no
// matching Linear workflow state in the team, or in the workspace for a
// project. Approval needs both; without them an order can reach review but
// never be approved or sent back.
func (t *Tracker) MissingApprovalStates(ctx context.Context) ([]tracker.IssueState, error) {
	var variables map[string]any
	if t.opts.Team != "" {
		variables = map[string]any{"filter": map[string]any{"team": map[string]any{"key": map[string]any{"eq": t.opts.Team}}}}
	}
	var data workflowStatesData
	if err := t.client.do(ctx, workflowStatesQuery, variables, &data); err != nil {
		return nil, fmt.Errorf("list linear workflow states: %w", err)
	}
	var missing []tracker.IssueState
	for _, approval := range approvalStates {
		want := approval.name
		if override := t.opts.States[string(approval.state)]; override != "" {
			want = override
		}
		found := false
		for _, state := range data.WorkflowStates.Nodes {
			if strings.EqualFold(strings.TrimSpace(state.Name), want) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, approval.state)
		}
	}
	return missing, nil
}

// queryIssues reads every page of issues matching filter.
func (t *Tracker) queryIssues(ctx context.Context, filter map[string]any) ([]tracker.Issue, error) {
	var issues []tracker.Issue
	var after any
	for {
		var data issuesData
		variables := map[string]any{"filter": filter, "first": pageSize, "after": after}
		if err := t.client.do(ctx, issuesQuery, variables, &data); err != nil {
			return nil, err
		}
		for _, node := range data.Issues.Nodes {
			issues = append(issues, t.toIssue(node))
		}
		page := data.Issues.PageInfo
		if !page.HasNextPage {
			return issues, nil
		}
		if page.EndCursor == "" {
			return nil, errors.New("linear page has more issues but no end cursor")
		}
		after = page.EndCursor
	}
}

// toIssue converts a Linear issue to a tracker Issue. An open "blocks"
// relation makes it BlockedBy that issue; a todo issue with blockers is
// blocked.
func (t *Tracker) toIssue(node issueNode) tracker.Issue {
	issue := tracker.Issue{
		Key:            node.Identifier,
		ID:             node.ID,
		Title:          node.Title,
		Description:    node.Description,
		State:          normalizeState(node.State.Name, node.State.Type, t.opts.States),
		StateChangedAt: node.stateChangedAt(),
		Priority:       int(node.Priority),
		URL:            node.URL,
	}
	for _, label := range node.Labels.Nodes {
		issue.Labels = append(issue.Labels, label.Name)
	}
	for _, relation := range node.InverseRelations.Nodes {
		if relation.Type != "blocks" {
			continue
		}
		switch relation.Issue.State.Type {
		case "completed", "canceled":
			continue
		}
		issue.BlockedBy = append(issue.BlockedBy, relation.Issue.Identifier)
	}
	if len(issue.BlockedBy) > 0 && issue.State == tracker.IssueTodo {
		issue.State = tracker.IssueBlocked
	}
	return issue
}
