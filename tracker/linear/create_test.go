package linear

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/tracker"
)

// createTargetReplies answer PrepareCreate: the team, the opt-in label and
// the team's workflow states.
func createTargetReplies() []reply {
	return []reply{{file: "teams_eng.json"}, {file: "labels_polaris.json"}, {file: "workflow_states_team.json"}}
}

func TestCreateFilesIssueOptedInAndEligible(t *testing.T) {
	replies := append(createTargetReplies(),
		reply{file: "issues_empty.json"},    // no issue for the request yet
		reply{file: "labels_extra.json"},    // Improvement
		reply{file: "issue_create_ok.json"}, // issueCreate
		reply{file: "issue_create_ok.json"}, // second create, no request ID
	)
	fake, srv := newFakeLinear(t, replies...)
	tr := newTestTracker(srv, teamOptions(), nil)

	issue, err := tr.Create(context.Background(), tracker.CreateInput{
		RequestID:   "web-1",
		Title:       "Add dark mode",
		Description: "Follow the system setting.\n\n- keep contrast",
		Labels:      []string{"POLARIS", "Improvement"},
		Priority:    3,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := tracker.Issue{
		Key:            "ENG-124",
		ID:             "9a1f0c2e-5b7d-4e8a-9c3b-0d6e1f2a3b4c",
		Title:          "Add dark mode",
		Description:    "Follow the system setting.\n\n* keep contrast",
		State:          tracker.IssueTodo,
		StateChangedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		Labels:         []string{"polaris", "Improvement"},
		Priority:       3,
		URL:            "https://linear.app/acme/issue/ENG-124/add-dark-mode",
	}
	if !reflect.DeepEqual(issue, want) {
		t.Fatalf("issue = %#v\nwant %#v", issue, want)
	}

	reqs := fake.requests()
	if len(reqs) != 6 {
		t.Fatalf("requests = %d, want 6", len(reqs))
	}
	wantTeam := jsonValue(t, map[string]any{"filter": map[string]any{"key": map[string]any{"eq": "ENG"}}})
	if !strings.Contains(reqs[0].query, "teams(") || !reflect.DeepEqual(jsonValue(t, reqs[0].variables), wantTeam) {
		t.Fatalf("team request = %#v", reqs[0])
	}
	wantLabels := jsonValue(t, map[string]any{"filter": map[string]any{"and": []any{
		map[string]any{"or": []any{map[string]any{"name": map[string]any{"eqIgnoreCase": "polaris"}}}},
		map[string]any{"or": []any{
			map[string]any{"team": map[string]any{"id": map[string]any{"eq": "team-eng"}}},
			map[string]any{"team": map[string]any{"null": true}},
		}},
	}}})
	if !strings.Contains(reqs[1].query, "issueLabels(") || !reflect.DeepEqual(jsonValue(t, reqs[1].variables), wantLabels) {
		t.Fatalf("label request = %#v", reqs[1])
	}
	requestID := requestIssueID("web-1")
	wantGet := jsonValue(t, map[string]any{"filter": map[string]any{"id": map[string]any{"in": []string{requestID}}}, "first": 1, "after": nil})
	if !reflect.DeepEqual(jsonValue(t, reqs[3].variables), wantGet) {
		t.Fatalf("lookup variables = %#v, want %#v", reqs[3].variables, wantGet)
	}
	create := reqs[5]
	if !strings.Contains(create.query, "issueCreate(input: $input)") {
		t.Fatalf("create query = %q", create.query)
	}
	// User text travels only in variables, never in the query.
	if strings.Contains(create.query, "dark mode") {
		t.Fatalf("create query holds user text: %q", create.query)
	}
	wantInput := jsonValue(t, map[string]any{"input": map[string]any{
		"id":          requestID,
		"teamId":      "team-eng",
		"title":       "Add dark mode",
		"description": "Follow the system setting.\n\n- keep contrast",
		// The team's polaris label wins over the workspace's "Polaris".
		"labelIds": []string{"label-polaris", "label-improvement"},
		"stateId":  "state-todo",
		"priority": 3,
	}})
	if got := jsonValue(t, create.variables); !reflect.DeepEqual(got, wantInput) {
		t.Fatalf("create variables = %#v\nwant %#v", got, wantInput)
	}

	// The target is resolved once; with no request ID there is no lookup
	// and no client-chosen id, and with no extra labels no label read.
	if _, err := tr.Create(context.Background(), tracker.CreateInput{Title: "Second"}); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	reqs = fake.requests()
	if len(reqs) != 7 {
		t.Fatalf("requests = %d, want 7 (one issueCreate)", len(reqs))
	}
	wantInput = jsonValue(t, map[string]any{"input": map[string]any{
		"teamId": "team-eng", "title": "Second", "labelIds": []string{"label-polaris"}, "stateId": "state-todo", "priority": 0,
	}})
	if got := jsonValue(t, reqs[6].variables); !reflect.DeepEqual(got, wantInput) {
		t.Fatalf("second create variables = %#v\nwant %#v", got, wantInput)
	}
}

// TestCreateInBacklogFilesInTheBacklogState files a cleanup issue with the
// opt-in label but in the team's backlog state, which Polaris does not
// schedule until someone moves it.
func TestCreateInBacklogFilesInTheBacklogState(t *testing.T) {
	fake, srv := newFakeLinear(t, append(createTargetReplies(), reply{file: "issue_create_ok.json"})...)
	tr := newTestTracker(srv, teamOptions(), nil)
	if _, err := tr.Create(context.Background(), tracker.CreateInput{Title: "Remove asyncAfter delays", Labels: []string{"polaris"}, Backlog: true}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	reqs := fake.requests()
	want := jsonValue(t, map[string]any{"input": map[string]any{
		"teamId": "team-eng", "title": "Remove asyncAfter delays", "labelIds": []string{"label-polaris"}, "stateId": "state-backlog", "priority": 0,
	}})
	if got := jsonValue(t, reqs[len(reqs)-1].variables); !reflect.DeepEqual(got, want) {
		t.Fatalf("create variables = %#v\nwant %#v", got, want)
	}
}

func TestCreateInBacklogNeedsABacklogState(t *testing.T) {
	_, srv := newFakeLinear(t, reply{file: "teams_eng.json"}, reply{file: "labels_polaris.json"}, reply{file: "workflow_states_no_backlog.json"})
	tr := newTestTracker(srv, teamOptions(), nil)
	_, err := tr.Create(context.Background(), tracker.CreateInput{Title: "Remove asyncAfter delays", Backlog: true})
	if err == nil || !strings.Contains(err.Error(), "no backlog state") {
		t.Fatalf("Create in a team with no backlog state: %v, want it named", err)
	}
}

func TestCreateRetryReturnsFiledIssue(t *testing.T) {
	fake, srv := newFakeLinear(t, append(createTargetReplies(), reply{file: "issues_created.json"})...)
	tr := newTestTracker(srv, teamOptions(), nil)

	issue, err := tr.Create(context.Background(), tracker.CreateInput{RequestID: "web-1", Title: "Add dark mode"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if issue.Key != "ENG-124" {
		t.Fatalf("key = %q, want ENG-124", issue.Key)
	}
	for _, req := range fake.requests() {
		if strings.Contains(req.query, "issueCreate") {
			t.Fatalf("retry sent issueCreate")
		}
	}
}

func TestCreateUnknownLabelIsInvalid(t *testing.T) {
	fake, srv := newFakeLinear(t, append(createTargetReplies(), reply{file: "issues_empty.json"}, reply{file: "labels_extra.json"})...)
	tr := newTestTracker(srv, teamOptions(), nil)

	_, err := tr.Create(context.Background(), tracker.CreateInput{RequestID: "web-1", Title: "t", Labels: []string{"Improvement", "Nope"}})
	if !errors.Is(err, tracker.ErrInvalidCreate) || !strings.Contains(err.Error(), "linear labels not found: Nope") {
		t.Fatalf("err = %v, want ErrInvalidCreate naming Nope", err)
	}
	if n := len(fake.requests()); n != 5 {
		t.Fatalf("requests = %d, want 5 (no issueCreate)", n)
	}
}

func TestCreateRejectsInvalidInputWithoutRequests(t *testing.T) {
	fake, srv := newFakeLinear(t)
	tr := newTestTracker(srv, teamOptions(), nil)

	_, err := tr.Create(context.Background(), tracker.CreateInput{Title: strings.Repeat("x", tracker.MaxTitleLength+1)})
	if !errors.Is(err, tracker.ErrInvalidCreate) {
		t.Fatalf("err = %v, want ErrInvalidCreate", err)
	}
	if n := len(fake.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}

func TestPrepareCreateFailures(t *testing.T) {
	tests := []struct {
		name    string
		opts    Options
		replies []reply
		want    string
	}{
		{
			name:    "project spans teams",
			opts:    Options{Project: "web", Label: "polaris", EligibleStates: []string{"Todo"}},
			replies: []reply{{file: "projects_two_teams.json"}},
			want:    "spans 2 teams",
		},
		{
			name:    "label missing",
			opts:    teamOptions(),
			replies: []reply{{file: "teams_eng.json"}, {file: "issues_empty.json"}},
			want:    `linear label "polaris" not found`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, srv := newFakeLinear(t, tt.replies...)
			tr := newTestTracker(srv, tt.opts, nil)
			if err := tr.PrepareCreate(context.Background()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("PrepareCreate err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRequestIssueIDIsStableV4(t *testing.T) {
	id := requestIssueID("web-1")
	if id != requestIssueID("web-1") || id == requestIssueID("web-2") {
		t.Fatalf("request IDs not stable and distinct: %s", id)
	}
	if len(id) != 36 || id[14] != '4' || !strings.ContainsRune("89ab", rune(id[19])) {
		t.Fatalf("id %s is not a v4-format UUID", id)
	}
}
