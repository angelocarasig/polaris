// Package local is the tracker backed by .polaris/todos.md. A checked box is
// done; an unchecked item under "## Backlog" is other, which Polaris leaves
// alone; every other state lives in .polaris/state/tracker-local.json as
// {key: {state, changed_at}}, and an unchecked item with no entry is todo.
// You approve or rework a local issue by editing that file.
//
// Create files new items under "## Inbox" (the Polaris UI's New issue
// dialog), or "## Backlog" when asked. The tracker never edits an item's
// text: the todo and refine skills edit todos.md directly.
package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/tracker"
)

// StateFileName is the state file's name inside .polaris/state.
const StateFileName = "tracker-local.json"

// Tracker is the local tracker. It is safe for concurrent use within one
// process; the files themselves are replaced atomically.
type Tracker struct {
	todosPath string
	statePath string
	lockPath  string
	now       func() time.Time
	mu        sync.Mutex
}

var _ tracker.Tracker = (*Tracker)(nil)

// New returns the local tracker for the project with the given layout.
func New(layout paths.Layout) *Tracker {
	return &Tracker{
		todosPath: layout.Todos,
		statePath: filepath.Join(layout.State, StateFileName),
		lockPath:  filepath.Join(layout.State, LockFileName),
		now:       time.Now,
	}
}

// stateEntry is one issue's saved state in tracker-local.json.
type stateEntry struct {
	State     tracker.IssueState `json:"state"`
	ChangedAt time.Time          `json:"changed_at"`
}

// ListEligible returns every issue that is neither done nor cancelled, nor
// in the Backlog section.
func (t *Tracker) ListEligible(context.Context) ([]tracker.Issue, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	all, err := t.issues()
	if err != nil {
		return nil, err
	}
	eligible := make([]tracker.Issue, 0, len(all))
	for _, issue := range all {
		if !issue.State.Terminal() && issue.State != tracker.IssueOther {
			eligible = append(eligible, issue)
		}
	}
	return eligible, nil
}

// Get returns the issues with the given keys, in todos.md order.
func (t *Tracker) Get(_ context.Context, keys []string) ([]tracker.Issue, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	all, err := t.issues()
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(keys))
	for _, key := range keys {
		want[key] = true
	}
	found := make([]tracker.Issue, 0, len(keys))
	for _, issue := range all {
		if want[issue.Key] {
			found = append(found, issue)
		}
	}
	return found, nil
}

// Transition moves the issue to state. Done ticks its box and drops its saved
// entry; any other state unticks the box and is saved with the time it
// changed. A transition to the state the issue already has writes nothing.
func (t *Tracker) Transition(_ context.Context, ref tracker.Ref, state tracker.IssueState) error {
	if !state.Valid() || state == tracker.IssueOther {
		return fmt.Errorf("local tracker state %q unsupported", state)
	}
	key := ref.Key
	if key == "" {
		key = ref.ID
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Every todos.md writer holds the file lock, so a transition never
	// replaces the file under a concurrent Create.
	lock, err := acquireLock(t.lockPath)
	if err != nil {
		return err
	}
	defer lock.Close()

	found, err := setChecked(t.todosPath, key, state == tracker.IssueDone)
	if err != nil {
		return fmt.Errorf("update %s: %w", t.todosPath, err)
	}
	if !found {
		return fmt.Errorf("local issue %q: %w", key, tracker.ErrNotFound)
	}

	entries, err := t.readState()
	if err != nil {
		return err
	}
	current, saved := entries[key]
	switch {
	case (state == tracker.IssueDone || state == tracker.IssueTodo) && !saved:
		// Unsaved means checked-and-done or unchecked-and-todo already.
		return nil
	case state == tracker.IssueDone:
		delete(entries, key)
	case saved && current.State == state:
		return nil
	default:
		entries[key] = stateEntry{State: state, ChangedAt: t.now().UTC()}
	}
	return t.writeState(entries)
}

// UpsertWorkpad does nothing: the local tracker has no comments.
func (t *Tracker) UpsertWorkpad(context.Context, tracker.Ref, string) error { return nil }

// AttachLink does nothing: the local tracker has no attachments.
func (t *Tracker) AttachLink(context.Context, tracker.Ref, string, string) error { return nil }

// issues reads todos.md and merges in saved states. A checked box is done
// whatever the state file says.
func (t *Tracker) issues() ([]tracker.Issue, error) {
	parsed, err := readTodos(t.todosPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", t.todosPath, err)
	}
	entries, err := t.readState()
	if err != nil {
		return nil, err
	}
	issues := make([]tracker.Issue, 0, len(parsed.items))
	for _, item := range parsed.items {
		issue := tracker.Issue{
			Key:         item.key,
			ID:          item.key,
			Title:       item.title,
			Description: item.description,
			State:       tracker.IssueTodo,
			Labels:      item.tags,
			Plan:        item.plan,
			Meta:        itemMeta(item),
		}
		if strings.EqualFold(item.section, BacklogSection) {
			// Like Linear's backlog: Polaris leaves it alone.
			issue.State = tracker.IssueOther
		} else if entry, ok := entries[item.key]; ok {
			issue.State = entry.State
			issue.StateChangedAt = entry.ChangedAt
		}
		if item.done {
			issue.State = tracker.IssueDone
			issue.StateChangedAt = time.Time{}
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

func itemMeta(item todo) map[string]string {
	meta := map[string]string{}
	if item.section != "" {
		meta["section"] = item.section
	}
	if item.estimate != "" {
		meta["estimate"] = item.estimate
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func (t *Tracker) readState() (map[string]stateEntry, error) {
	entries := map[string]stateEntry{}
	data, err := os.ReadFile(t.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", t.statePath, err)
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse %s: %w", t.statePath, err)
	}
	for key, entry := range entries {
		if !entry.State.Valid() {
			return nil, fmt.Errorf("parse %s: issue %q has unknown state %q", t.statePath, key, entry.State)
		}
	}
	return entries, nil
}

func (t *Tracker) writeState(entries map[string]stateEntry) error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", t.statePath, err)
	}
	if err := filex.WriteFileAtomic(t.statePath, append(data, '\n')); err != nil {
		return fmt.Errorf("write %s: %w", t.statePath, err)
	}
	return nil
}
