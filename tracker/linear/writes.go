package linear

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/tracker"
)

// issueStateQuery reads what a transition needs: the issue's current state
// and its team, whose workflow states it moves between.
const issueStateQuery = `query PolarisIssueState($id: String!) {
  issue(id: $id) {
    id
    identifier
    state { id name type }
    team { id key }
  }
}`

const issueUpdateMutation = `mutation PolarisIssueUpdate($id: String!, $input: IssueUpdateInput!) {
  issueUpdate(id: $id, input: $input) { success }
}`

// workpadQuery finds the issue's workpad comments by their marker.
const workpadQuery = `query PolarisWorkpad($id: String!, $filter: CommentFilter) {
  issue(id: $id) {
    id
    comments(first: 10, filter: $filter) { nodes { id body } }
  }
}`

const commentCreateMutation = `mutation PolarisCommentCreate($input: CommentCreateInput!) {
  commentCreate(input: $input) { success comment { id } }
}`

const commentUpdateMutation = `mutation PolarisCommentUpdate($id: String!, $input: CommentUpdateInput!) {
  commentUpdate(id: $id, input: $input) { success }
}`

const attachmentCreateMutation = `mutation PolarisAttachmentCreate($input: AttachmentCreateInput!) {
  attachmentCreate(input: $input) { success }
}`

type issueStateData struct {
	Issue *struct {
		ID         string        `json:"id"`
		Identifier string        `json:"identifier"`
		State      workflowState `json:"state"`
		Team       struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"team"`
	} `json:"issue"`
}

type workpadData struct {
	Issue *struct {
		ID       string `json:"id"`
		Comments struct {
			Nodes []struct {
				ID   string `json:"id"`
				Body string `json:"body"`
			} `json:"nodes"`
		} `json:"comments"`
	} `json:"issue"`
}

// mutationResult decodes any payload's success flag, keyed by mutation name.
type mutationResult map[string]struct {
	Success bool `json:"success"`
}

type commentCreateData struct {
	CommentCreate struct {
		Success bool `json:"success"`
		Comment *struct {
			ID string `json:"id"`
		} `json:"comment"`
	} `json:"commentCreate"`
}

// workpadComment is the workpad comment Polaris last wrote on an issue.
type workpadComment struct {
	id, body string
}

// stateTarget is how a normalized state is found among a team's workflow
// states: by its conventional names, then by the first state of stateType.
type stateTarget struct {
	names     []string
	stateType string
}

// stateTargets lists the states Polaris writes. Merging and rework are
// approval states with no workflow type of their own, so they match by name
// only: a type fallback would land on In Progress.
var stateTargets = map[tracker.IssueState]stateTarget{
	tracker.IssueTodo:       {names: []string{"Todo"}, stateType: "unstarted"},
	tracker.IssueInProgress: {names: []string{"In Progress"}, stateType: "started"},
	tracker.IssueInReview:   {names: []string{"In Review"}, stateType: "started"},
	tracker.IssueMerging:    {names: []string{"Merging"}},
	tracker.IssueRework:     {names: []string{"Rework"}},
	tracker.IssueDone:       {names: []string{"Done"}, stateType: "completed"},
	tracker.IssueCancelled:  {names: []string{"Canceled", "Cancelled"}, stateType: "canceled"},
}

// Transition moves the issue to state with issueUpdate. It does nothing when
// the issue is already in state, so Linear's own GitHub automation and a
// retried effect never fight over it.
func (t *Tracker) Transition(ctx context.Context, ref tracker.Ref, state tracker.IssueState) error {
	id := refID(ref)
	if id == "" {
		return errNoIssue
	}
	if _, ok := stateTargets[state]; !ok {
		return fmt.Errorf("linear issue %s: state %q unsupported", id, state)
	}
	var data issueStateData
	if err := t.client.do(ctx, issueStateQuery, map[string]any{"id": id}, &data); err != nil {
		return fmt.Errorf("read linear issue %s: %w", id, err)
	}
	if data.Issue == nil {
		return fmt.Errorf("linear issue %s: %w", id, tracker.ErrNotFound)
	}
	issue := data.Issue
	if normalizeState(issue.State.Name, issue.State.Type, t.opts.States) == state {
		return nil
	}

	target, err := t.resolveState(ctx, issue.Team.ID, state)
	if err != nil {
		return fmt.Errorf("linear issue %s: %w", issue.Identifier, err)
	}
	if target.ID == issue.State.ID {
		return nil
	}
	var result mutationResult
	variables := map[string]any{"id": issue.ID, "input": map[string]any{"stateId": target.ID}}
	if err := t.client.do(ctx, issueUpdateMutation, variables, &result); err != nil {
		if isEntityNotFound(err, "WorkflowState") {
			// The cached state was deleted or replaced: read the team's
			// states again on the retry.
			t.forgetWorkflowStates(issue.Team.ID)
		}
		return fmt.Errorf("move linear issue %s to %s: %w", issue.Identifier, target.Name, err)
	}
	if !result["issueUpdate"].Success {
		return fmt.Errorf("move linear issue %s to %s: issueUpdate unsuccessful", issue.Identifier, target.Name)
	}
	// The move can take the issue into or out of the eligible states.
	t.forgetEligible()
	return nil
}

// resolveState returns the team's workflow state for a normalized state:
// the states override first, then the conventional names, then the first
// state (by position) of the matching type. Each team's states are read once.
func (t *Tracker) resolveState(ctx context.Context, teamID string, state tracker.IssueState) (workflowState, error) {
	states, err := t.workflowStatesFor(ctx, teamID)
	if err != nil {
		return workflowState{}, err
	}
	target := stateTargets[state]
	names := target.names
	if override := strings.TrimSpace(t.opts.States[string(state)]); override != "" {
		names = append([]string{override}, names...)
	}
	for _, name := range names {
		for _, candidate := range states {
			if strings.EqualFold(strings.TrimSpace(candidate.Name), name) {
				return candidate, nil
			}
		}
	}
	if target.stateType != "" {
		for _, candidate := range states {
			if strings.EqualFold(candidate.Type, target.stateType) {
				t.logger().Info("linear state resolved by type",
					"state", string(state), "type", target.stateType, "linear_state", candidate.Name)
				return candidate, nil
			}
		}
	}
	return workflowState{}, fmt.Errorf("team has no workflow state for %s (want %s)", state, strings.Join(names, " or "))
}

// workflowStatesFor returns the team's workflow states sorted by position,
// reading them on first use.
func (t *Tracker) workflowStatesFor(ctx context.Context, teamID string) ([]workflowState, error) {
	t.statesMu.Lock()
	cached, ok := t.teamStates[teamID]
	t.statesMu.Unlock()
	if ok {
		return cached, nil
	}

	var data workflowStatesData
	variables := map[string]any{"filter": map[string]any{"team": map[string]any{"id": map[string]any{"eq": teamID}}}}
	if err := t.client.do(ctx, workflowStatesQuery, variables, &data); err != nil {
		return nil, fmt.Errorf("list linear workflow states: %w", err)
	}
	states := slices.Clone(data.WorkflowStates.Nodes)
	slices.SortStableFunc(states, func(a, b workflowState) int { return cmp.Compare(a.Position, b.Position) })

	t.statesMu.Lock()
	defer t.statesMu.Unlock()
	if t.teamStates == nil {
		t.teamStates = map[string][]workflowState{}
	}
	t.teamStates[teamID] = states
	return states, nil
}

// forgetWorkflowStates drops the team's cached workflow states.
func (t *Tracker) forgetWorkflowStates(teamID string) {
	t.statesMu.Lock()
	defer t.statesMu.Unlock()
	delete(t.teamStates, teamID)
}

// UpsertWorkpad keeps one workpad comment on the issue: it updates the
// comment containing tracker.WorkpadMarker, or creates it when there is
// none. An unchanged body sends no update.
//
// The comment Polaris last wrote is remembered per issue, so a repeat of
// the same body sends nothing and a new body is one commentUpdate. Only the
// first write per issue in a process, or one whose remembered comment has
// gone (deleted in Linear), reads the issue's comments to find it.
func (t *Tracker) UpsertWorkpad(ctx context.Context, ref tracker.Ref, markdown string) error {
	id := refID(ref)
	if id == "" {
		return errNoIssue
	}
	if !strings.Contains(markdown, tracker.WorkpadMarker) {
		return fmt.Errorf("linear issue %s workpad: markdown has no %s marker", id, tracker.WorkpadMarker)
	}
	if known, ok := t.knownWorkpad(id); ok {
		if known.body == markdown {
			return nil
		}
		err := t.updateWorkpad(ctx, id, known.id, markdown)
		if !isEntityNotFound(err, "Comment") {
			return err
		}
		// Deleted since Polaris wrote it: look for the comment again.
		t.forgetWorkpad(id)
	}
	return t.findAndUpsertWorkpad(ctx, id, markdown)
}

// updateWorkpad replaces comment commentID's body with markdown and
// remembers it as the issue's workpad.
func (t *Tracker) updateWorkpad(ctx context.Context, id, commentID, markdown string) error {
	var result mutationResult
	variables := map[string]any{"id": commentID, "input": map[string]any{"body": markdown}}
	if err := t.client.do(ctx, commentUpdateMutation, variables, &result); err != nil {
		return fmt.Errorf("update linear issue %s workpad: %w", id, err)
	}
	if !result["commentUpdate"].Success {
		return fmt.Errorf("linear issue %s workpad: commentUpdate unsuccessful", id)
	}
	t.rememberWorkpad(id, workpadComment{id: commentID, body: markdown})
	return nil
}

// findAndUpsertWorkpad reads the issue's workpad comment, then updates it or
// creates it.
func (t *Tracker) findAndUpsertWorkpad(ctx context.Context, id, markdown string) error {
	var data workpadData
	variables := map[string]any{
		"id":     id,
		"filter": map[string]any{"body": map[string]any{"contains": tracker.WorkpadMarker}},
	}
	if err := t.client.do(ctx, workpadQuery, variables, &data); err != nil {
		return fmt.Errorf("read linear issue %s workpad: %w", id, err)
	}
	if data.Issue == nil {
		return fmt.Errorf("linear issue %s: %w", id, tracker.ErrNotFound)
	}

	if comments := data.Issue.Comments.Nodes; len(comments) > 0 {
		if comments[0].Body == markdown {
			t.rememberWorkpad(id, workpadComment{id: comments[0].ID, body: markdown})
			return nil
		}
		err := t.updateWorkpad(ctx, id, comments[0].ID, markdown)
		if !isEntityNotFound(err, "Comment") {
			return err
		}
		// Deleted between the read and the update: create it again.
	}

	var result commentCreateData
	variables = map[string]any{"input": map[string]any{"issueId": data.Issue.ID, "body": markdown}}
	if err := t.client.do(ctx, commentCreateMutation, variables, &result); err != nil {
		return fmt.Errorf("create linear issue %s workpad: %w", id, err)
	}
	if !result.CommentCreate.Success {
		return fmt.Errorf("linear issue %s workpad: commentCreate unsuccessful", id)
	}
	if c := result.CommentCreate.Comment; c != nil && c.ID != "" {
		t.rememberWorkpad(id, workpadComment{id: c.ID, body: markdown})
	}
	return nil
}

func (t *Tracker) knownWorkpad(id string) (workpadComment, bool) {
	t.workpadMu.Lock()
	defer t.workpadMu.Unlock()
	known, ok := t.workpads[id]
	return known, ok
}

func (t *Tracker) rememberWorkpad(id string, comment workpadComment) {
	t.workpadMu.Lock()
	defer t.workpadMu.Unlock()
	if t.workpads == nil {
		t.workpads = map[string]workpadComment{}
	}
	t.workpads[id] = comment
}

func (t *Tracker) forgetWorkpad(id string) {
	t.workpadMu.Lock()
	defer t.workpadMu.Unlock()
	delete(t.workpads, id)
}

// AttachLink attaches url to the issue with attachmentCreate. Linear keeps
// one attachment per issue and URL, so attaching again updates it in place.
func (t *Tracker) AttachLink(ctx context.Context, ref tracker.Ref, url, title string) error {
	id := refID(ref)
	if id == "" {
		return errNoIssue
	}
	url = strings.TrimSpace(url)
	if url == "" {
		return fmt.Errorf("linear issue %s link: url is empty", id)
	}
	if strings.TrimSpace(title) == "" {
		title = url
	}
	var result mutationResult
	variables := map[string]any{"input": map[string]any{"issueId": id, "url": url, "title": title}}
	if err := t.client.do(ctx, attachmentCreateMutation, variables, &result); err != nil {
		return fmt.Errorf("attach link to linear issue %s: %w", id, err)
	}
	if !result["attachmentCreate"].Success {
		return fmt.Errorf("attach link to linear issue %s: attachmentCreate unsuccessful", id)
	}
	return nil
}

// refID returns the identifier to address ref by: Linear's issue UUID when
// known, else the issue identifier, which Linear accepts in the same place.
func refID(ref tracker.Ref) string {
	if id := strings.TrimSpace(ref.ID); id != "" {
		return id
	}
	return strings.TrimSpace(ref.Key)
}

func (t *Tracker) logger() *slog.Logger {
	if t.opts.Logger == nil {
		return slog.Default()
	}
	return t.opts.Logger
}

// errNoIssue is returned for an empty reference.
var errNoIssue = errors.New("linear issue reference is empty")
