package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/tracker"
)

const sampleTodos = `# Todos

<!-- next-id: 9 -->

## Inbox

1. [ ] Fix the   flaky test #bug ~small
2. [x] Ship the board #ui
not a todo line

## Delivery

3. [ ] Tracker interface [[plans/120-delivery-model/overview]] ~large #infra #go
7. [X] Old done item
`

func newTestTracker(t *testing.T, todos string) (*Tracker, paths.Layout) {
	t.Helper()
	layout := paths.New(t.TempDir())
	if todos != "" {
		if err := os.MkdirAll(layout.Root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(layout.Todos, []byte(todos), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tr := New(layout)
	tr.now = func() time.Time { return time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC) }
	return tr, layout
}

func TestParseTodos(t *testing.T) {
	tr, _ := newTestTracker(t, sampleTodos)
	got, err := tr.Get(context.Background(), []string{"1", "2", "3", "7"})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := []tracker.Issue{
		{Key: "1", ID: "1", Title: "Fix the flaky test", State: tracker.IssueTodo, Labels: []string{"bug"},
			Meta: map[string]string{"section": "Inbox", "estimate": "small"}},
		{Key: "2", ID: "2", Title: "Ship the board", State: tracker.IssueDone, Labels: []string{"ui"},
			Meta: map[string]string{"section": "Inbox"}},
		{Key: "3", ID: "3", Title: "Tracker interface", State: tracker.IssueTodo, Labels: []string{"infra", "go"},
			Plan: ".polaris/brain/plans/120-delivery-model/overview.md",
			Meta: map[string]string{"section": "Delivery", "estimate": "large"}},
		{Key: "7", ID: "7", Title: "Old done item", State: tracker.IssueDone,
			Meta: map[string]string{"section": "Delivery"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("issues mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestParseTodosNextID(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		want  int
	}{
		{name: "comment wins", lines: []string{"<!-- next-id: 9 -->", "3. [ ] a"}, want: 9},
		{name: "max plus one without comment", lines: []string{"3. [ ] a", "12. [x] b", "4. [ ] c"}, want: 13},
		{name: "empty", lines: nil, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseTodos(tt.lines).nextID; got != tt.want {
				t.Fatalf("nextID = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestListEligibleSkipsDoneAndCancelled(t *testing.T) {
	tr, _ := newTestTracker(t, sampleTodos)
	ctx := context.Background()
	if err := tr.Transition(ctx, tracker.Ref{Key: "3"}, tracker.IssueCancelled); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	got, err := tr.ListEligible(ctx)
	if err != nil {
		t.Fatalf("ListEligible: %v", err)
	}
	if len(got) != 1 || got[0].Key != "1" {
		t.Fatalf("eligible = %#v, want only issue 1", got)
	}
}

func TestMissingTodosIsEmptyBacklog(t *testing.T) {
	tr, _ := newTestTracker(t, "")
	got, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatalf("ListEligible: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("eligible = %#v, want none", got)
	}
}

func TestTransitionDoneTicksBox(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	ctx := context.Background()
	if err := tr.Transition(ctx, tracker.Ref{Key: "1"}, tracker.IssueDone); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	data := readFile(t, layout.Todos)
	if !contains(data, "1. [x] Fix the   flaky test #bug ~small\n") {
		t.Fatalf("box not ticked:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(layout.State, StateFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("done should not write the state file, stat err = %v", err)
	}
	got := getOne(t, tr, "1")
	if got.State != tracker.IssueDone {
		t.Fatalf("state = %q, want done", got.State)
	}
}

func TestTransitionReworkIsSavedAndReturned(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	ctx := context.Background()
	if err := tr.Transition(ctx, tracker.Ref{Key: "3"}, tracker.IssueRework); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	got := getOne(t, tr, "3")
	if got.State != tracker.IssueRework {
		t.Fatalf("state = %q, want rework", got.State)
	}
	if !got.StateChangedAt.Equal(tr.now()) {
		t.Fatalf("StateChangedAt = %v, want %v", got.StateChangedAt, tr.now())
	}
	want := "{\n  \"3\": {\n    \"state\": \"rework\",\n    \"changed_at\": \"2026-11-29T10:00:00Z\"\n  }\n}\n"
	if data := readFile(t, filepath.Join(layout.State, StateFileName)); data != want {
		t.Fatalf("state file:\n%s\nwant:\n%s", data, want)
	}

	// Done afterwards ticks the box and drops the saved state.
	if err := tr.Transition(ctx, tracker.Ref{Key: "3"}, tracker.IssueDone); err != nil {
		t.Fatalf("Transition done: %v", err)
	}
	if data := readFile(t, filepath.Join(layout.State, StateFileName)); data != "{}\n" {
		t.Fatalf("state file after done = %q, want {}", data)
	}
}

func TestTransitionFromDoneUnticksBox(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	if err := tr.Transition(context.Background(), tracker.Ref{Key: "2"}, tracker.IssueInReview); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if data := readFile(t, layout.Todos); !contains(data, "2. [ ] Ship the board #ui\n") {
		t.Fatalf("box not unticked:\n%s", data)
	}
	if got := getOne(t, tr, "2"); got.State != tracker.IssueInReview {
		t.Fatalf("state = %q, want in_review", got.State)
	}
}

func TestCheckedBoxWinsOverSavedState(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	stateFile := filepath.Join(layout.State, StateFileName)
	if err := os.MkdirAll(layout.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte(`{"2":{"state":"merging","changed_at":"2026-11-28T00:00:00Z"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := getOne(t, tr, "2"); got.State != tracker.IssueDone {
		t.Fatalf("state = %q, want done", got.State)
	}
}

func TestTransitionTwiceChangesNothing(t *testing.T) {
	for _, state := range []tracker.IssueState{tracker.IssueDone, tracker.IssueRework} {
		t.Run(string(state), func(t *testing.T) {
			tr, layout := newTestTracker(t, sampleTodos)
			ctx := context.Background()
			if err := tr.Transition(ctx, tracker.Ref{Key: "1"}, state); err != nil {
				t.Fatalf("first Transition: %v", err)
			}
			stateFile := filepath.Join(layout.State, StateFileName)
			todosBefore, stateBefore := readFile(t, layout.Todos), readOptional(t, stateFile)

			tr.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
			if err := tr.Transition(ctx, tracker.Ref{Key: "1"}, state); err != nil {
				t.Fatalf("second Transition: %v", err)
			}
			if got := readFile(t, layout.Todos); got != todosBefore {
				t.Fatalf("todos changed on repeat:\n%s", got)
			}
			if got := readOptional(t, stateFile); got != stateBefore {
				t.Fatalf("state file changed on repeat:\n%s", got)
			}
		})
	}
}

func TestTransitionTodoOnUnsavedItemWritesNothing(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	if err := tr.Transition(context.Background(), tracker.Ref{Key: "1"}, tracker.IssueTodo); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if got := readFile(t, layout.Todos); got != sampleTodos {
		t.Fatalf("todos changed:\n%s", got)
	}
	if got := readOptional(t, filepath.Join(layout.State, StateFileName)); got != "" {
		t.Fatalf("state file written for an item already todo:\n%s", got)
	}
}

func TestTransitionUnknownKeyIsNotFound(t *testing.T) {
	tr, _ := newTestTracker(t, sampleTodos)
	err := tr.Transition(context.Background(), tracker.Ref{Key: "plan-cleanup"}, tracker.IssueDone)
	if !errors.Is(err, tracker.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTransitionRejectsOther(t *testing.T) {
	tr, _ := newTestTracker(t, sampleTodos)
	if err := tr.Transition(context.Background(), tracker.Ref{Key: "1"}, tracker.IssueOther); err == nil {
		t.Fatal("expected an error for state other")
	}
}

func TestWorkpadAndLinkDoNothing(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	ctx := context.Background()
	if err := tr.UpsertWorkpad(ctx, tracker.Ref{Key: "1"}, "# pad"); err != nil {
		t.Fatalf("UpsertWorkpad: %v", err)
	}
	if err := tr.AttachLink(ctx, tracker.Ref{Key: "1"}, "https://example.com/pr/1", "PR"); err != nil {
		t.Fatalf("AttachLink: %v", err)
	}
	if got := readFile(t, layout.Todos); got != sampleTodos {
		t.Fatalf("todos changed:\n%s", got)
	}
}

func getOne(t *testing.T, tr *Tracker, key string) tracker.Issue {
	t.Helper()
	got, err := tr.Get(context.Background(), []string{key})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Get(%q) returned %d issues", key, len(got))
	}
	return got[0]
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readOptional(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
