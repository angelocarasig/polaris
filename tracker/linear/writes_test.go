package linear

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/tracker"
)

var testRef = tracker.Ref{ID: "uuid-eng-4", Key: "ENG-4"}

func TestTransitionResolvesStatesOnceAndUpdates(t *testing.T) {
	fake, srv := newFakeLinear(t,
		reply{file: "issue_state_todo.json"},
		reply{file: "workflow_states_team.json"},
		reply{file: "issue_update_ok.json"},
		reply{file: "issue_state_todo.json"},
		reply{file: "issue_update_ok.json"},
	)
	tr := newTestTracker(srv, teamOptions(), nil)

	if err := tr.Transition(context.Background(), testRef, tracker.IssueDone); err != nil {
		t.Fatalf("Transition(done): %v", err)
	}
	if err := tr.Transition(context.Background(), testRef, tracker.IssueCancelled); err != nil {
		t.Fatalf("Transition(cancelled): %v", err)
	}

	reqs := fake.requests()
	if len(reqs) != 5 {
		t.Fatalf("requests = %d, want 5 (workflow states read once)", len(reqs))
	}
	if got := reqs[0].variables["id"]; got != "uuid-eng-4" {
		t.Fatalf("issue query id = %v, want uuid-eng-4", got)
	}
	wantFilter := jsonValue(t, map[string]any{"team": map[string]any{"id": map[string]any{"eq": "team-eng"}}})
	if !strings.Contains(reqs[1].query, "workflowStates(") || !reflect.DeepEqual(reqs[1].variables["filter"], wantFilter) {
		t.Fatalf("states request = %#v, want workflowStates filtered by team id", reqs[1])
	}
	for i, wantState := range map[int]string{2: "state-done", 4: "state-canceled"} {
		req := reqs[i]
		if !strings.Contains(req.query, "issueUpdate(") {
			t.Fatalf("request %d = %q, want issueUpdate", i, req.query)
		}
		want := jsonValue(t, map[string]any{"id": "uuid-eng-4", "input": map[string]any{"stateId": wantState}})
		if got := jsonValue(t, req.variables); !reflect.DeepEqual(got, want) {
			t.Fatalf("request %d variables = %#v, want %#v", i, got, want)
		}
	}
}

func TestTransitionSkipsMatchingState(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "issue_state_in_review.json"})
	tr := newTestTracker(srv, teamOptions(), nil)

	if err := tr.Transition(context.Background(), testRef, tracker.IssueInReview); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if n := len(fake.requests()); n != 1 {
		t.Fatalf("requests = %d, want only the state read", n)
	}
}

func TestResolveStateOrder(t *testing.T) {
	tests := []struct {
		name      string
		overrides map[string]string
		state     tracker.IssueState
		want      string
		wantErr   bool
		wantLog   bool
	}{
		{name: "conventional name", state: tracker.IssueTodo, want: "state-todo"},
		{name: "override first", overrides: map[string]string{"in_review": "Code Review"}, state: tracker.IssueInReview, want: "state-review"},
		// Without the override, In Review has no name match: the first
		// started state by position is Doing.
		{name: "type fallback by position", state: tracker.IssueInReview, want: "state-progress", wantLog: true},
		{name: "approval state by name", state: tracker.IssueMerging, want: "state-merging"},
		{name: "approval state never falls back", state: tracker.IssueRework, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, srv := newFakeLinear(t, reply{file: "workflow_states_team.json"})
			var logs bytes.Buffer
			opts := teamOptions()
			opts.States = tt.overrides
			opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			tr := newTestTracker(srv, opts, nil)

			got, err := tr.resolveState(context.Background(), "team-eng", tt.state)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveState = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveState: %v", err)
			}
			if got.ID != tt.want {
				t.Fatalf("resolveState = %s, want %s", got.ID, tt.want)
			}
			if logged := strings.Contains(logs.String(), "resolved by type"); logged != tt.wantLog {
				t.Fatalf("type fallback logged = %v, want %v (logs %q)", logged, tt.wantLog, logs.String())
			}
		})
	}
}

func TestTransitionErrors(t *testing.T) {
	t.Run("unknown issue", func(t *testing.T) {
		_, srv := newFakeLinear(t, reply{file: "error_not_found.json"})
		tr := newTestTracker(srv, teamOptions(), nil)
		err := tr.Transition(context.Background(), testRef, tracker.IssueDone)
		if !errors.Is(err, tracker.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("unsupported state sends nothing", func(t *testing.T) {
		fake, srv := newFakeLinear(t)
		tr := newTestTracker(srv, teamOptions(), nil)
		for _, state := range []tracker.IssueState{tracker.IssueBlocked, tracker.IssueOther} {
			if err := tr.Transition(context.Background(), testRef, state); err == nil {
				t.Fatalf("Transition(%s) = nil, want an error", state)
			}
		}
		if n := len(fake.requests()); n != 0 {
			t.Fatalf("requests = %d, want 0", n)
		}
	})
	t.Run("unsuccessful update", func(t *testing.T) {
		_, srv := newFakeLinear(t,
			reply{file: "issue_state_todo.json"},
			reply{file: "workflow_states_team.json"},
			reply{file: "comment_create_ok.json"}, // no issueUpdate key: success false
		)
		tr := newTestTracker(srv, teamOptions(), nil)
		if err := tr.Transition(context.Background(), testRef, tracker.IssueDone); err == nil || !strings.Contains(err.Error(), "unsuccessful") {
			t.Fatalf("err = %v, want issueUpdate unsuccessful", err)
		}
	})
}

func TestUpsertWorkpadCreatesThenUpdates(t *testing.T) {
	pad := tracker.WorkpadMarker + "\nnew pad"
	fake, srv := newFakeLinear(t,
		reply{file: "workpad_none.json"},
		reply{file: "comment_create_ok.json"},
		reply{file: "workpad_existing.json"},
		reply{file: "comment_update_ok.json"},
	)
	tr := newTestTracker(srv, teamOptions(), nil)

	// The same body twice: the second write is remembered and sends nothing.
	for range 2 {
		if err := tr.UpsertWorkpad(context.Background(), testRef, pad); err != nil {
			t.Fatalf("UpsertWorkpad: %v", err)
		}
	}
	if n := len(fake.requests()); n != 2 {
		t.Fatalf("requests = %d, want 2 (read, create; the repeat sends nothing)", n)
	}
	// A new process doesn't know the comment: it finds it by the marker.
	if err := newTestTracker(srv, teamOptions(), nil).UpsertWorkpad(context.Background(), testRef, pad); err != nil {
		t.Fatalf("UpsertWorkpad in a new tracker: %v", err)
	}

	reqs := fake.requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d, want 4", len(reqs))
	}
	wantFilter := jsonValue(t, map[string]any{"body": map[string]any{"contains": tracker.WorkpadMarker}})
	if got := reqs[0].variables["filter"]; !reflect.DeepEqual(got, wantFilter) {
		t.Fatalf("comment filter = %#v, want %#v", got, wantFilter)
	}
	wantCreate := jsonValue(t, map[string]any{"input": map[string]any{"issueId": "uuid-eng-4", "body": pad}})
	if !strings.Contains(reqs[1].query, "commentCreate(") || !reflect.DeepEqual(jsonValue(t, reqs[1].variables), wantCreate) {
		t.Fatalf("create request = %#v", reqs[1])
	}
	wantUpdate := jsonValue(t, map[string]any{"id": "comment-pad", "input": map[string]any{"body": pad}})
	if !strings.Contains(reqs[3].query, "commentUpdate(") || !reflect.DeepEqual(jsonValue(t, reqs[3].variables), wantUpdate) {
		t.Fatalf("update request = %#v", reqs[3])
	}
}

func TestTransitionStaleStateRereadsWorkflowStates(t *testing.T) {
	fake, srv := newFakeLinear(t,
		reply{file: "issue_state_todo.json"},
		reply{file: "workflow_states_team.json"},
		reply{file: "error_state_not_found.json"},
		reply{file: "issue_state_todo.json"},
		reply{file: "workflow_states_team.json"},
		reply{file: "issue_update_ok.json"},
	)
	tr := newTestTracker(srv, teamOptions(), nil)

	err := tr.Transition(context.Background(), testRef, tracker.IssueDone)
	if err == nil || errors.Is(err, tracker.ErrNotFound) || !isEntityNotFound(err, "WorkflowState") {
		t.Fatalf("err = %v, want a missing WorkflowState that is not ErrNotFound", err)
	}
	if err := tr.Transition(context.Background(), testRef, tracker.IssueDone); err != nil {
		t.Fatalf("retry: %v", err)
	}
	reqs := fake.requests()
	if len(reqs) != 6 || !strings.Contains(reqs[4].query, "workflowStates(") {
		t.Fatalf("requests = %d, want the retry to read workflow states again", len(reqs))
	}
}

func TestUpsertWorkpadRecreatesDeletedComment(t *testing.T) {
	pad := tracker.WorkpadMarker + "\nnew pad"
	fake, srv := newFakeLinear(t,
		reply{file: "workpad_existing.json"},
		reply{file: "error_comment_not_found.json"},
		reply{file: "comment_create_ok.json"},
	)
	tr := newTestTracker(srv, teamOptions(), nil)

	if err := tr.UpsertWorkpad(context.Background(), testRef, pad); err != nil {
		t.Fatalf("UpsertWorkpad: %v", err)
	}
	reqs := fake.requests()
	if len(reqs) != 3 || !strings.Contains(reqs[1].query, "commentUpdate(") || !strings.Contains(reqs[2].query, "commentCreate(") {
		t.Fatalf("requests = %#v, want read, update, then create", reqs)
	}
}

func TestUpsertWorkpadDeletedCommentRecreatedOnce(t *testing.T) {
	_, srv := newFakeLinear(t,
		reply{file: "workpad_existing.json"},
		reply{file: "error_comment_not_found.json"},
		reply{file: "error_comment_not_found.json"},
	)
	tr := newTestTracker(srv, teamOptions(), nil)
	err := tr.UpsertWorkpad(context.Background(), testRef, tracker.WorkpadMarker+"\nnew pad")
	if err == nil || errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("err = %v, want a plain error after one create", err)
	}
}

func TestUpsertWorkpadUnchangedSendsNoUpdate(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "workpad_existing.json"})
	tr := newTestTracker(srv, teamOptions(), nil)

	if err := tr.UpsertWorkpad(context.Background(), testRef, tracker.WorkpadMarker+"\nold pad"); err != nil {
		t.Fatalf("UpsertWorkpad: %v", err)
	}
	if n := len(fake.requests()); n != 1 {
		t.Fatalf("requests = %d, want only the comment read", n)
	}
}

func TestUpsertWorkpadNeedsMarker(t *testing.T) {
	fake, srv := newFakeLinear(t)
	tr := newTestTracker(srv, teamOptions(), nil)
	if err := tr.UpsertWorkpad(context.Background(), testRef, "no marker"); err == nil {
		t.Fatal("UpsertWorkpad = nil, want an error")
	}
	if n := len(fake.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}

func TestAttachLink(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "attachment_create_ok.json"})
	tr := newTestTracker(srv, teamOptions(), nil)

	if err := tr.AttachLink(context.Background(), testRef, "https://github.com/o/r/pull/7", "PR #7"); err != nil {
		t.Fatalf("AttachLink: %v", err)
	}
	reqs := fake.requests()
	want := jsonValue(t, map[string]any{"input": map[string]any{
		"issueId": "uuid-eng-4", "url": "https://github.com/o/r/pull/7", "title": "PR #7",
	}})
	if len(reqs) != 1 || !strings.Contains(reqs[0].query, "attachmentCreate(") || !reflect.DeepEqual(jsonValue(t, reqs[0].variables), want) {
		t.Fatalf("requests = %#v, want one attachmentCreate", reqs)
	}
}

func TestWritesAddressByKeyWithoutID(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "attachment_create_ok.json"})
	tr := newTestTracker(srv, teamOptions(), nil)
	if err := tr.AttachLink(context.Background(), tracker.Ref{Key: "ENG-4"}, "https://x.test/pr", ""); err != nil {
		t.Fatalf("AttachLink: %v", err)
	}
	input := fake.requests()[0].variables["input"].(map[string]any)
	if input["issueId"] != "ENG-4" || input["title"] != "https://x.test/pr" {
		t.Fatalf("input = %#v, want issueId ENG-4 and the url as title", input)
	}
	if err := tr.AttachLink(context.Background(), tracker.Ref{}, "https://x.test/pr", ""); err == nil {
		t.Fatal("AttachLink with an empty ref = nil, want an error")
	}
}
