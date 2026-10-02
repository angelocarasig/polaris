package linear

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/angelocarasig/polaris/tracker"
)

const teamsQuery = `query PolarisTeam($filter: TeamFilter) {
  teams(first: 2, filter: $filter) { nodes { id key } }
}`

const projectsQuery = `query PolarisProject($filter: ProjectFilter) {
  projects(first: 2, filter: $filter) {
    nodes { id teams(first: 10) { nodes { id key } } }
  }
}`

const issueLabelsQuery = `query PolarisIssueLabels($filter: IssueLabelFilter) {
  issueLabels(first: 250, filter: $filter) { nodes { id name team { id } } }
}`

const issueCreateMutation = `mutation PolarisIssueCreate($input: IssueCreateInput!) {
  issueCreate(input: $input) {
    success
    issue {` + issueFields + `
    }
  }
}`

type teamNode struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

type teamsData struct {
	Teams struct {
		Nodes []teamNode `json:"nodes"`
	} `json:"teams"`
}

type projectsData struct {
	Projects struct {
		Nodes []struct {
			ID    string `json:"id"`
			Teams struct {
				Nodes []teamNode `json:"nodes"`
			} `json:"teams"`
		} `json:"nodes"`
	} `json:"projects"`
}

type labelNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Team is nil for a workspace label.
	Team *struct {
		ID string `json:"id"`
	} `json:"team"`
}

type issueLabelsData struct {
	IssueLabels struct {
		Nodes []labelNode `json:"nodes"`
	} `json:"issueLabels"`
}

type issueCreateData struct {
	IssueCreate struct {
		Success bool       `json:"success"`
		Issue   *issueNode `json:"issue"`
	} `json:"issueCreate"`
}

// createTarget is where Create files issues: the team (and project, when
// configured), the opt-in label and the first eligible workflow state, so a
// new issue is one ListEligible returns.
type createTarget struct {
	teamID    string
	projectID string
	labelID   string
	stateID   string
	stateName string
}

// createTargetCache holds the resolved createTarget. A failed resolve is
// not cached, so the next Create tries again.
type createTargetCache struct {
	mu     sync.Mutex
	target *createTarget
}

// PrepareCreate resolves the team, opt-in label and workflow state Create
// files issues with. polaris start calls it once; Create resolves them on
// first use if it failed then.
func (t *Tracker) PrepareCreate(ctx context.Context) error {
	_, err := t.createTarget(ctx)
	return err
}

func (t *Tracker) createTarget(ctx context.Context) (createTarget, error) {
	t.create.mu.Lock()
	defer t.create.mu.Unlock()
	if t.create.target != nil {
		return *t.create.target, nil
	}
	target, err := t.resolveCreateTarget(ctx)
	if err != nil {
		return createTarget{}, err
	}
	t.create.target = &target
	return target, nil
}

func (t *Tracker) resolveCreateTarget(ctx context.Context) (createTarget, error) {
	var target createTarget
	switch {
	case t.opts.Team != "":
		var data teamsData
		variables := map[string]any{"filter": map[string]any{"key": map[string]any{"eq": t.opts.Team}}}
		if err := t.client.do(ctx, teamsQuery, variables, &data); err != nil {
			return createTarget{}, fmt.Errorf("read linear team %s: %w", t.opts.Team, err)
		}
		if len(data.Teams.Nodes) == 0 {
			return createTarget{}, fmt.Errorf("linear team %s not found", t.opts.Team)
		}
		target.teamID = data.Teams.Nodes[0].ID
	case t.opts.Project != "":
		var data projectsData
		variables := map[string]any{"filter": map[string]any{"slugId": map[string]any{"eq": t.opts.Project}}}
		if err := t.client.do(ctx, projectsQuery, variables, &data); err != nil {
			return createTarget{}, fmt.Errorf("read linear project %s: %w", t.opts.Project, err)
		}
		if len(data.Projects.Nodes) == 0 {
			return createTarget{}, fmt.Errorf("linear project %s not found", t.opts.Project)
		}
		project := data.Projects.Nodes[0]
		if n := len(project.Teams.Nodes); n != 1 {
			return createTarget{}, fmt.Errorf("linear project %s spans %d teams, so new issues have no team; set [tracker.linear] team instead", t.opts.Project, n)
		}
		target.teamID = project.Teams.Nodes[0].ID
		target.projectID = project.ID
	default:
		return createTarget{}, fmt.Errorf("linear tracker has no team or project")
	}

	labels, err := t.findLabels(ctx, target.teamID, []string{t.opts.Label})
	if err != nil {
		return createTarget{}, err
	}
	if len(labels) == 0 {
		return createTarget{}, fmt.Errorf("linear label %q not found; create it in Linear so new issues opt in", t.opts.Label)
	}
	target.labelID = labels[0].ID

	state, err := t.eligibleState(ctx, target.teamID)
	if err != nil {
		return createTarget{}, err
	}
	target.stateID, target.stateName = state.ID, state.Name
	return target, nil
}

// eligibleState returns the team's workflow state for new issues: the first
// eligible state by name, else the team's Todo state.
func (t *Tracker) eligibleState(ctx context.Context, teamID string) (workflowState, error) {
	states, err := t.workflowStatesFor(ctx, teamID)
	if err != nil {
		return workflowState{}, err
	}
	for _, name := range t.opts.EligibleStates {
		for _, state := range states {
			if strings.EqualFold(strings.TrimSpace(state.Name), strings.TrimSpace(name)) {
				return state, nil
			}
		}
	}
	state, err := t.resolveState(ctx, teamID, tracker.IssueTodo)
	if err != nil {
		return workflowState{}, fmt.Errorf("linear team has no state for new issues: %w", err)
	}
	return state, nil
}

// backlogState returns the team's backlog: the first state of Linear's
// backlog type, by position, preferring one named Backlog.
func (t *Tracker) backlogState(ctx context.Context, teamID string) (workflowState, error) {
	states, err := t.workflowStatesFor(ctx, teamID)
	if err != nil {
		return workflowState{}, err
	}
	var found *workflowState
	for i, state := range states {
		if !strings.EqualFold(state.Type, "backlog") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(state.Name), "backlog") {
			return state, nil
		}
		if found == nil {
			found = &states[i]
		}
	}
	if found == nil {
		return workflowState{}, errors.New("linear team has no backlog state to file the issue in; add one, or file it without --backlog")
	}
	return *found, nil
}

// findLabels returns the team's or workspace's labels named in names,
// matched case-insensitively, one per name found, in names order. A team
// label wins over a workspace label of the same name.
func (t *Tracker) findLabels(ctx context.Context, teamID string, names []string) ([]labelNode, error) {
	if len(names) == 0 {
		return nil, nil
	}
	byName := make([]any, 0, len(names))
	for _, name := range names {
		byName = append(byName, map[string]any{"name": map[string]any{"eqIgnoreCase": name}})
	}
	filter := map[string]any{"and": []any{
		map[string]any{"or": byName},
		map[string]any{"or": []any{
			map[string]any{"team": map[string]any{"id": map[string]any{"eq": teamID}}},
			map[string]any{"team": map[string]any{"null": true}},
		}},
	}}
	var data issueLabelsData
	if err := t.client.do(ctx, issueLabelsQuery, map[string]any{"filter": filter}, &data); err != nil {
		return nil, fmt.Errorf("read linear labels: %w", err)
	}
	found := make([]labelNode, 0, len(names))
	for _, name := range names {
		var match *labelNode
		for i, label := range data.IssueLabels.Nodes {
			if !strings.EqualFold(strings.TrimSpace(label.Name), strings.TrimSpace(name)) {
				continue
			}
			if match == nil || (label.Team != nil && match.Team == nil) {
				match = &data.IssueLabels.Nodes[i]
			}
		}
		if match != nil {
			found = append(found, *match)
		}
	}
	return found, nil
}

// Create files the issue with issueCreate in the configured team (and
// project), with the opt-in label and the first eligible state, so the next
// sync schedules it. With a RequestID the issue's UUID derives from it: a
// retry finds the issue the first attempt filed and returns it.
func (t *Tracker) Create(ctx context.Context, in tracker.CreateInput) (tracker.Issue, error) {
	in, err := tracker.NormalizeCreate(in)
	if err != nil {
		return tracker.Issue{}, err
	}
	target, err := t.createTarget(ctx)
	if err != nil {
		return tracker.Issue{}, err
	}

	var id string
	if in.RequestID != "" {
		id = requestIssueID(in.RequestID)
		existing, err := t.Get(ctx, []string{id})
		if err != nil {
			return tracker.Issue{}, err
		}
		if len(existing) > 0 {
			return existing[0], nil
		}
	}

	labelIDs := []string{target.labelID}
	var extra []string
	for _, name := range in.Labels {
		if !strings.EqualFold(name, t.opts.Label) {
			extra = append(extra, name)
		}
	}
	labels, err := t.findLabels(ctx, target.teamID, extra)
	if err != nil {
		return tracker.Issue{}, err
	}
	if missing := missingLabels(extra, labels); len(missing) > 0 {
		return tracker.Issue{}, fmt.Errorf("%w: linear labels not found: %s", tracker.ErrInvalidCreate, strings.Join(missing, ", "))
	}
	for _, label := range labels {
		if !slices.Contains(labelIDs, label.ID) {
			labelIDs = append(labelIDs, label.ID)
		}
	}

	stateID := target.stateID
	if in.Backlog {
		backlog, err := t.backlogState(ctx, target.teamID)
		if err != nil {
			return tracker.Issue{}, err
		}
		stateID = backlog.ID
	}
	input := map[string]any{
		"teamId":   target.teamID,
		"title":    in.Title,
		"labelIds": labelIDs,
		"stateId":  stateID,
		"priority": in.Priority,
	}
	if in.Description != "" {
		input["description"] = in.Description
	}
	if target.projectID != "" {
		input["projectId"] = target.projectID
	}
	if id != "" {
		input["id"] = id
	}
	var data issueCreateData
	if err := t.client.do(ctx, issueCreateMutation, map[string]any{"input": input}, &data); err != nil {
		if isEntityNotFound(err, "WorkflowState") || isEntityNotFound(err, "IssueLabel") || isEntityNotFound(err, "Team") {
			// A cached reference went stale: resolve again on the retry.
			t.forgetCreateTarget(target.teamID)
		}
		return tracker.Issue{}, fmt.Errorf("create linear issue: %w", err)
	}
	if !data.IssueCreate.Success || data.IssueCreate.Issue == nil {
		return tracker.Issue{}, fmt.Errorf("create linear issue: issueCreate unsuccessful")
	}
	// The new issue is eligible: the next ListEligible must see it.
	t.forgetEligible()
	return t.toIssue(*data.IssueCreate.Issue), nil
}

// forgetCreateTarget drops the resolved create target and the team's
// workflow states.
func (t *Tracker) forgetCreateTarget(teamID string) {
	t.create.mu.Lock()
	t.create.target = nil
	t.create.mu.Unlock()
	t.forgetWorkflowStates(teamID)
}

// missingLabels returns the names with no label in found.
func missingLabels(names []string, found []labelNode) []string {
	var missing []string
	for _, name := range names {
		if !slices.ContainsFunc(found, func(label labelNode) bool {
			return strings.EqualFold(strings.TrimSpace(label.Name), name)
		}) {
			missing = append(missing, name)
		}
	}
	return missing
}

// requestIssueID derives the issue UUID for a create request: a v4-format
// UUID from the request ID's SHA-256, so every attempt asks for the same ID.
func requestIssueID(requestID string) string {
	sum := sha256.Sum256([]byte("polaris-issue-create:" + requestID))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
