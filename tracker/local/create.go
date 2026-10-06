package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/tracker"
)

const (
	// InboxSection is the todos.md section Create files new items under.
	InboxSection = "Inbox"
	// ParkedSection holds items Polaris leaves alone, in state other, until
	// someone moves them to another section; Create files a backlog item
	// there. Any other section, "## Backlog" included, is scheduled.
	ParkedSection = "Parked"
	// LockFileName is the advisory lock inside .polaris/state that every
	// todos.md writer in Polaris holds.
	LockFileName = "todos.lock"
)

var (
	// lockTimeout bounds how long a writer waits for another.
	lockTimeout       = 5 * time.Second
	lockRetryInterval = 25 * time.Millisecond
)

// reLabel is the label form todos.md can hold as a #tag.
var reLabel = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Create appends `N. [ ] title #labels` under the "## Inbox" section of
// todos.md, or "## Parked" for a backlog item, creating the section (and
// the file) when missing, with the
// description indented beneath it. N is the next-id counter, which Create
// advances; it is never below one past the highest key, so a stale counter
// cannot reuse an ID. The local tracker has no priorities, so a priority is
// refused.
//
// With a request ID, the item carries it on a marker line right under it
// (`<!-- polaris:request <id> -->`), written in the same atomic replace as
// the item. A retry finds the marker and returns that item, so a crash at
// any point files at most one item.
//
// Create holds an advisory file lock while it reads and replaces todos.md,
// so concurrent creates, in this process or another, get distinct keys.
func (t *Tracker) Create(_ context.Context, in tracker.CreateInput) (tracker.Issue, error) {
	in, err := tracker.NormalizeCreate(in)
	if err != nil {
		return tracker.Issue{}, err
	}
	if in.Priority != 0 {
		return tracker.Issue{}, fmt.Errorf("%w: local tracker has no priorities", tracker.ErrInvalidCreate)
	}
	for _, label := range in.Labels {
		if !reLabel.MatchString(label) {
			return tracker.Issue{}, fmt.Errorf("%w: local label %q has a character outside letters, digits, _ and -",
				tracker.ErrInvalidCreate, label)
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	lock, err := acquireLock(t.lockPath)
	if err != nil {
		return tracker.Issue{}, err
	}
	defer lock.Close()

	lines, err := readLines(t.todosPath)
	if errors.Is(err, os.ErrNotExist) {
		lines = []string{"# Todos"}
	} else if err != nil {
		return tracker.Issue{}, fmt.Errorf("read %s: %w", t.todosPath, err)
	}
	parsed := parseTodos(lines)
	if in.RequestID != "" {
		for _, item := range parsed.items {
			if item.requestID == in.RequestID {
				return t.issue(item.key)
			}
		}
	}

	id := max(parsed.nextID, parsed.maxID+1)
	key := strconv.Itoa(id)
	section := InboxSection
	if in.Backlog {
		section = ParkedSection
	}
	lines = insertItem(lines, section, itemLines(key, in))
	lines = setNextID(lines, id+1)
	if err := filex.WriteFileAtomic(t.todosPath, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		return tracker.Issue{}, fmt.Errorf("write %s: %w", t.todosPath, err)
	}
	return t.issue(key)
}

// issue returns the item with key.
func (t *Tracker) issue(key string) (tracker.Issue, error) {
	all, err := t.issues()
	if err != nil {
		return tracker.Issue{}, err
	}
	for _, issue := range all {
		if issue.Key == key {
			return issue, nil
		}
	}
	return tracker.Issue{}, fmt.Errorf("local issue %q gone from %s: %w", key, t.todosPath, tracker.ErrNotFound)
}

// itemLines renders a new unchecked item, its request marker and its
// indented description.
func itemLines(key string, in tracker.CreateInput) []string {
	var b strings.Builder
	b.WriteString(key + ". [ ] " + in.Title)
	for _, label := range in.Labels {
		b.WriteString(" #" + label)
	}
	out := []string{b.String()}
	if in.RequestID != "" {
		// NormalizeCreate limits request IDs to [A-Za-z0-9._:-], so the
		// marker can never close its comment early.
		out = append(out, descriptionIndent+"<!-- polaris:request "+in.RequestID+" -->")
	}
	if in.Description == "" {
		return out
	}
	for _, line := range strings.Split(in.Description, "\n") {
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, descriptionIndent+line)
	}
	return out
}

// insertItem puts item at the end of section, adding the section at the end
// of the file when there is none.
func insertItem(lines []string, section string, item []string) []string {
	heading := sectionIndex(lines, section)
	if heading < 0 {
		if n := len(lines); n > 0 && strings.TrimSpace(lines[n-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, "## "+section, "")
		return append(lines, item...)
	}
	end := len(lines)
	for i := heading + 1; i < len(lines); i++ {
		if reSectionHeading.MatchString(lines[i]) {
			end = i
			break
		}
	}
	at := heading + 1
	for i := end - 1; i > heading; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			at = i + 1
			break
		}
	}
	insert := item
	if at == heading+1 {
		insert = append([]string{""}, item...)
	}
	if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
		insert = append(insert, "")
	}
	return slices.Insert(lines, at, insert...)
}

// setNextID sets the next-id comment to next, adding it above the Inbox
// heading when the file has none.
func setNextID(lines []string, next int) []string {
	comment := "<!-- next-id: " + strconv.Itoa(next) + " -->"
	for i, line := range lines {
		if reNextID.MatchString(line) {
			lines[i] = comment
			return lines
		}
	}
	at := max(sectionIndex(lines, InboxSection), 0)
	return slices.Insert(lines, at, comment, "")
}

// sectionIndex returns the line of the "## name" heading, or -1.
func sectionIndex(lines []string, name string) int {
	for i, line := range lines {
		if m := reSectionHeading.FindStringSubmatch(line); len(m) == 2 && strings.EqualFold(strings.TrimSpace(m[1]), name) {
			return i
		}
	}
	return -1
}

// acquireLock takes the advisory lock at path, retrying until lockTimeout.
func acquireLock(path string) (*lockfile.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	deadline := time.Now().Add(lockTimeout)
	for {
		lock, err := lockfile.TryLock(path)
		if err == nil {
			return lock, nil
		}
		var held *lockfile.AlreadyLockedError
		if !errors.As(err, &held) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("todos.md lock held by another writer after %s: %s", lockTimeout, path)
		}
		time.Sleep(lockRetryInterval)
	}
}
