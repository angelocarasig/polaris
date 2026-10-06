package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/tracker"
)

func TestCreateAppendsUnderInboxWithNextID(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)

	issue, err := tr.Create(context.Background(), tracker.CreateInput{
		Title:       "Add dark mode",
		Description: "Follow the system setting.\n\n  - keep contrast",
		Labels:      []string{"ui", "polish"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := tracker.Issue{
		Key: "9", ID: "9", Title: "Add dark mode", State: tracker.IssueTodo,
		Description: "Follow the system setting.\n\n  - keep contrast",
		Labels:      []string{"ui", "polish"},
		Meta:        map[string]string{"section": "Inbox"},
	}
	if !reflect.DeepEqual(issue, want) {
		t.Fatalf("issue = %#v\nwant %#v", issue, want)
	}

	// The new item goes after the section's last line, "not a todo line".
	wantFile := `# Todos

<!-- next-id: 10 -->

## Inbox

1. [ ] Fix the   flaky test #bug ~small
2. [x] Ship the board #ui
not a todo line
9. [ ] Add dark mode #ui #polish
   Follow the system setting.

     - keep contrast

## Delivery

3. [ ] Tracker interface [[plans/120-delivery-model/overview]] ~large #infra #go
7. [X] Old done item
`
	if got := readFile(t, layout.Todos); got != wantFile {
		t.Fatalf("todos.md =\n%s\nwant\n%s", got, wantFile)
	}

	// The new item is eligible and parses back the same.
	eligible, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(eligible, func(i tracker.Issue) bool { return reflect.DeepEqual(i, want) }) {
		t.Fatalf("eligible = %#v, want it to hold %#v", eligible, want)
	}
}

// TestCreateInBacklogFilesUnderParked files a cleanup item under "##
// Parked", which Polaris does not schedule: it is in state other, out of
// ListEligible, until someone moves it to another section.
func TestCreateInBacklogFilesUnderParked(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	issue, err := tr.Create(context.Background(), tracker.CreateInput{Title: "Remove asyncAfter delays", Labels: []string{"polaris"}, Backlog: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := tracker.Issue{
		Key: "9", ID: "9", Title: "Remove asyncAfter delays", State: tracker.IssueOther,
		Labels: []string{"polaris"}, Meta: map[string]string{"section": "Parked"},
	}
	if !reflect.DeepEqual(issue, want) {
		t.Fatalf("issue = %#v\nwant %#v", issue, want)
	}
	if got := readFile(t, layout.Todos); !strings.HasSuffix(got, "## Parked\n\n9. [ ] Remove asyncAfter delays #polaris\n") {
		t.Fatalf("todos.md =\n%s\nwant the item under a new Parked section", got)
	}
	eligible, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(eligible, func(i tracker.Issue) bool { return i.Key == "9" }) {
		t.Fatalf("eligible = %#v, want the parked item left out", eligible)
	}

	// Moved out of Parked by hand, it is an ordinary todo again.
	moved := strings.Replace(readFile(t, layout.Todos), "## Parked\n\n9. [ ] Remove asyncAfter delays #polaris\n", "", 1)
	moved = strings.Replace(moved, "## Inbox\n\n", "## Inbox\n\n9. [ ] Remove asyncAfter delays #polaris\n", 1)
	if err := os.WriteFile(layout.Todos, []byte(moved), 0o644); err != nil {
		t.Fatal(err)
	}
	eligible, err = tr.ListEligible(context.Background())
	if err != nil || !slices.ContainsFunc(eligible, func(i tracker.Issue) bool { return i.Key == "9" && i.State == tracker.IssueTodo }) {
		t.Fatalf("eligible = %#v, %v; want the moved item as a todo", eligible, err)
	}
}

// TestBacklogSectionIsScheduled keeps "## Backlog", the section the docs,
// cookbook and examples list work under, an ordinary section: its items are
// todos Polaris schedules. Only "## Parked" is left alone.
func TestBacklogSectionIsScheduled(t *testing.T) {
	tr, _ := newTestTracker(t, "# Todos\n\n## Backlog\n\n1. [ ] Add a hello-world CLI command\n\n## Parked\n\n2. [ ] Remove asyncAfter delays\n")
	eligible, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(eligible, func(i tracker.Issue) bool { return i.Key == "1" && i.State == tracker.IssueTodo }) {
		t.Fatalf("eligible = %#v, want item 1 under Backlog as a todo", eligible)
	}
	if slices.ContainsFunc(eligible, func(i tracker.Issue) bool { return i.Key == "2" }) {
		t.Fatalf("eligible = %#v, want item 2 under Parked left out", eligible)
	}
}

func TestCreateAddsInboxAndCounter(t *testing.T) {
	tests := []struct {
		name  string
		todos string
		want  string
	}{
		{
			name:  "missing file",
			todos: "",
			want:  "# Todos\n\n<!-- next-id: 2 -->\n\n## Inbox\n\n1. [ ] New thing\n",
		},
		{
			name:  "no inbox, no counter",
			todos: "---\npriority: []\n---\n\n# Todos\n\n## Work\n\n4. [ ] Old\n",
			want:  "---\npriority: []\n---\n\n# Todos\n\n## Work\n\n4. [ ] Old\n\n<!-- next-id: 6 -->\n\n## Inbox\n\n5. [ ] New thing\n",
		},
		{
			name:  "empty inbox before another section",
			todos: "# Todos\n\n<!-- next-id: 3 -->\n\n## Inbox\n## Later\n\n1. [ ] Old\n",
			want:  "# Todos\n\n<!-- next-id: 4 -->\n\n## Inbox\n\n3. [ ] New thing\n\n## Later\n\n1. [ ] Old\n",
		},
		{
			// A counter behind the highest key would reuse an ID.
			name:  "stale counter",
			todos: "# Todos\n\n<!-- next-id: 2 -->\n\n## Inbox\n\n7. [ ] Old\n",
			want:  "# Todos\n\n<!-- next-id: 9 -->\n\n## Inbox\n\n7. [ ] Old\n8. [ ] New thing\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, layout := newTestTracker(t, tt.todos)
			if _, err := tr.Create(context.Background(), tracker.CreateInput{Title: "New thing"}); err != nil {
				t.Fatalf("Create: %v", err)
			}
			if got := readFile(t, layout.Todos); got != tt.want {
				t.Fatalf("todos.md =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// A title or description can never add a second item, a heading or move the
// counter.
func TestCreateRefusesInjection(t *testing.T) {
	tr, layout := newTestTracker(t, "# Todos\n\n<!-- next-id: 1 -->\n\n## Inbox\n")

	issue, err := tr.Create(context.Background(), tracker.CreateInput{
		Title:       "Real\n2. [x] Injected\n<!-- next-id: 99 -->\n## Owned",
		Description: "2. [ ] Not an item\n## Not a heading\n<!-- next-id: 50 -->",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if issue.Key != "1" {
		t.Fatalf("key = %q, want 1", issue.Key)
	}
	all, err := tr.Get(context.Background(), []string{"1", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("items = %#v, want only the created one", all)
	}
	if want := "Real 2. [x] Injected <!-- next-id: 99 --> ## Owned"; all[0].Title != want {
		t.Fatalf("title = %q, want %q", all[0].Title, want)
	}
	if want := "2. [ ] Not an item\n## Not a heading\n<!-- next-id: 50 -->"; all[0].Description != want {
		t.Fatalf("description = %q, want %q", all[0].Description, want)
	}
	parsed, err := readTodos(layout.Todos)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.nextID != 2 {
		t.Fatalf("next id = %d, want 2", parsed.nextID)
	}
	if len(parsed.items) != 1 || parsed.items[0].section != "Inbox" {
		t.Fatalf("items = %#v, want one Inbox item", parsed.items)
	}
}

func TestCreateRejects(t *testing.T) {
	tests := []struct {
		name string
		in   tracker.CreateInput
	}{
		{name: "priority", in: tracker.CreateInput{Title: "t", Priority: 2}},
		{name: "label with space", in: tracker.CreateInput{Title: "t", Labels: []string{"needs design"}}},
		{name: "empty title", in: tracker.CreateInput{Title: "  "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, layout := newTestTracker(t, sampleTodos)
			if _, err := tr.Create(context.Background(), tt.in); !errors.Is(err, tracker.ErrInvalidCreate) {
				t.Fatalf("err = %v, want ErrInvalidCreate", err)
			}
			if got := readFile(t, layout.Todos); got != sampleTodos {
				t.Fatalf("todos.md changed:\n%s", got)
			}
		})
	}
}

func TestCreateSameRequestFilesOnce(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	in := tracker.CreateInput{RequestID: "web-1", Title: "Once"}

	first, err := tr.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	after := readFile(t, layout.Todos)
	again, err := tr.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create again: %v", err)
	}
	if again.Key != first.Key {
		t.Fatalf("retry key = %q, want %q", again.Key, first.Key)
	}
	if got := readFile(t, layout.Todos); got != after {
		t.Fatalf("retry changed todos.md:\n%s", got)
	}

	// A fresh tracker (a restarted loop) remembers the request too.
	restarted := New(layout)
	if issue, err := restarted.Create(context.Background(), in); err != nil || issue.Key != first.Key {
		t.Fatalf("restarted Create = %q, %v; want %q", issue.Key, err, first.Key)
	}
}

// The request lives in todos.md itself, written with the item, so a crash
// that loses any state file still files one item. The marker stays out of
// the description.
func TestCreateRetryAfterCrashFindsMarker(t *testing.T) {
	tr, layout := newTestTracker(t, "# Todos\n\n<!-- next-id: 1 -->\n\n## Inbox\n")
	in := tracker.CreateInput{RequestID: "issue-1f2e", Title: "Once", Description: "Body line"}

	first, err := tr.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := "# Todos\n\n<!-- next-id: 2 -->\n\n## Inbox\n\n1. [ ] Once\n   <!-- polaris:request issue-1f2e -->\n   Body line\n"
	if got := readFile(t, layout.Todos); got != want {
		t.Fatalf("todos.md = %q, want %q", got, want)
	}
	if first.Description != "Body line" {
		t.Fatalf("description = %q, want only the body", first.Description)
	}

	// Simulate a crash that lost everything but todos.md: no state files.
	if err := os.RemoveAll(layout.State); err != nil {
		t.Fatal(err)
	}
	again, err := New(layout).Create(context.Background(), in)
	if err != nil {
		t.Fatalf("retry Create: %v", err)
	}
	if again.Key != first.Key {
		t.Fatalf("retry key = %q, want %q", again.Key, first.Key)
	}
	parsed, err := readTodos(layout.Todos)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.items) != 1 {
		t.Fatalf("items = %d, want exactly 1", len(parsed.items))
	}
}

// Transition holds the todos.md file lock too: it waits for another writer.
func TestTransitionWaitsForFileLock(t *testing.T) {
	tr, layout := newTestTracker(t, sampleTodos)
	if err := os.MkdirAll(layout.State, 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := lockfile.TryLock(filepath.Join(layout.State, LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- tr.Transition(context.Background(), tracker.Ref{Key: "1"}, tracker.IssueDone) }()

	select {
	case err := <-done:
		t.Fatalf("Transition finished while the lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if got := readFile(t, layout.Todos); got != sampleTodos {
		t.Fatalf("todos.md changed while the lock was held:\n%s", got)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if got := readFile(t, layout.Todos); !strings.Contains(got, "1. [x] Fix the") {
		t.Fatalf("todos.md = %s, want item 1 ticked", got)
	}
}

// Only the line right under an item is its marker: one inside the
// description is plain text and claims no request.
func TestRequestMarkerOnlyUnderItem(t *testing.T) {
	parsed := parseTodos([]string{
		"1. [ ] First",
		"   <!-- polaris:request a -->",
		"   body",
		"2. [ ] Second",
		"   body",
		"   <!-- polaris:request b -->",
	})
	if got := parsed.items[0]; got.requestID != "a" || got.description != "body" {
		t.Fatalf("item 1 = %#v, want request a and body only", got)
	}
	if got := parsed.items[1]; got.requestID != "" || got.description != "body\n<!-- polaris:request b -->" {
		t.Fatalf("item 2 = %#v, want no request and the marker kept as text", got)
	}
}

// Concurrent creates, whether through one tracker or through two (as from
// two processes), get distinct keys and all land in the file.
func TestCreateConcurrentDistinctIDs(t *testing.T) {
	for _, shared := range []bool{true, false} {
		t.Run("shared="+strconv.FormatBool(shared), func(t *testing.T) {
			tr, layout := newTestTracker(t, sampleTodos)
			const n = 8
			keys := make([]string, n)
			errs := make([]error, n)
			var wg sync.WaitGroup
			for i := range n {
				wg.Add(1)
				go func() {
					defer wg.Done()
					writer := tr
					if !shared {
						writer = New(layout)
					}
					issue, err := writer.Create(context.Background(), tracker.CreateInput{Title: "Item " + strconv.Itoa(i)})
					keys[i], errs[i] = issue.Key, err
				}()
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("Create %d: %v", i, err)
				}
			}
			slices.Sort(keys)
			if got := slices.Compact(slices.Clone(keys)); len(got) != n {
				t.Fatalf("keys = %v, want %d distinct", keys, n)
			}
			parsed, err := readTodos(layout.Todos)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := len(parsed.items), 4+n; got != want {
				t.Fatalf("items = %d, want %d", got, want)
			}
			if got, want := parsed.nextID, 9+n; got != want {
				t.Fatalf("next id = %d, want %d", got, want)
			}
		})
	}
}

func TestParseDescriptions(t *testing.T) {
	parsed := parseTodos([]string{
		"1. [ ] First",
		"   line one",
		"",
		"     indented",
		"",
		"2. [ ] Second",
		"no indent ends nothing",
		"   orphan indented line",
		"## Next",
		"3. [ ] Third",
		"\ttabbed",
	})
	want := map[string]string{"1": "line one\n\n  indented", "2": "", "3": "tabbed"}
	for _, item := range parsed.items {
		if item.description != want[item.key] {
			t.Fatalf("item %s description = %q, want %q", item.key, item.description, want[item.key])
		}
	}
}
