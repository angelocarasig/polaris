// Package migrate converts a project from the legacy layout (.polaris.toml,
// .agents/, brain/, .worktrees/, runtime files directly in .polaris/) to the
// self-contained .polaris/ layout.
//
// Migration is split in three: Scan reads the project into a Scan value,
// Plan is a pure function from a Scan to the steps still needed, and Apply
// executes steps. Plan derives each step from what is still on disk, so
// re-planning after a successful Apply yields no steps.
package migrate

import (
	"errors"
	"fmt"
	"strings"
)

// Kind is the kind of a migration step.
type Kind string

const (
	// KindMove renames From to To.
	KindMove Kind = "move"
	// KindMoveWorktree relocates a linked git worktree from From to To with
	// `git worktree move` and `git worktree repair`.
	KindMoveWorktree Kind = "move_worktree"
	// KindWrite writes Content to To.
	KindWrite Kind = "write"
	// KindDeleteLine removes every line of From whose trimmed text equals
	// Content.
	KindDeleteLine Kind = "delete_line"
	// KindRelink re-points the symlink From at the target To.
	KindRelink Kind = "relink"
	// KindDelete removes From. With IfEmpty it removes a directory tree that
	// holds no files and fails otherwise.
	KindDelete Kind = "delete"
)

// MigrationStep is one filesystem change. From and To are slash-separated
// paths relative to the project root, except a relink's To, which is the
// literal symlink target.
type MigrationStep struct {
	Kind Kind
	From string
	To   string
	Note string
	// Content is the full file content for a write, and the line text for a
	// delete_line.
	Content string
	// IfEmpty makes a delete remove only a directory tree without files.
	IfEmpty bool
}

// String renders the step as one plan line.
func (s MigrationStep) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-13s ", s.Kind)
	switch s.Kind {
	case KindMove, KindMoveWorktree:
		fmt.Fprintf(&b, "%s -> %s", s.From, s.To)
	case KindWrite:
		b.WriteString(s.To)
	case KindDeleteLine:
		fmt.Fprintf(&b, "%s: %s", s.From, s.Content)
	case KindRelink:
		fmt.Fprintf(&b, "%s -> %s", s.From, s.To)
	case KindDelete:
		b.WriteString(s.From)
	}
	if s.Note != "" {
		fmt.Fprintf(&b, "  (%s)", s.Note)
	}
	return b.String()
}

// Result is a migration plan: the steps to run, in order, and warnings about
// things migrate does not change.
type Result struct {
	Steps    []MigrationStep
	Warnings []string
}

var (
	// ErrLinkedWorktree is returned when migrate runs from a linked worktree
	// instead of the main checkout.
	ErrLinkedWorktree = errors.New("polaris migrate must run from the main checkout, not a linked worktree")
	// ErrLockHeld is returned when a Polaris instance or merge lock is held.
	ErrLockHeld = errors.New("a Polaris lock is held; stop the loop and any merges, then retry")
	// ErrConflict is returned when a legacy path and its new location both
	// exist, so migrate cannot tell which one to keep.
	ErrConflict = errors.New("legacy and new paths both exist")
)
