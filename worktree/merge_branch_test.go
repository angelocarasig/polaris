package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// mergeFixture is an order worktree on branch "order" and an agent's
// sub-branch worktree on "order--a", both starting from the same commit.
func mergeFixture(t *testing.T) (orderWT, subWT string) {
	t.Helper()
	dir := setupTestRepo(t)
	orderWT = createWorktreeWithBranch(t, dir, "order", "order")
	subWT = createWorktreeWithBranch(t, dir, "order--a", "order--a")
	return orderWT, subWT
}

func commitIn(t *testing.T, wt, file, content, message string) {
	t.Helper()
	writeFile(t, filepath.Join(wt, file), content)
	runGitIn(t, wt, "add", file)
	runGitIn(t, wt, "commit", "-q", "-m", message)
}

func TestMergeBranchClean(t *testing.T) {
	orderWT, subWT := mergeFixture(t)
	commitIn(t, subWT, "zoom.swift", "let zoom = 2\n", "feat: add zoom")
	before := gitOutputIn(t, orderWT, "rev-parse", "HEAD")

	outcome, err := MergeBranch(context.Background(), orderWT, "order--a", "merge order--a")
	if err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if outcome.Head == before || outcome.Head != gitOutputIn(t, orderWT, "rev-parse", "HEAD") || len(outcome.Conflicts) != 0 {
		t.Fatalf("outcome = %+v, want a new head and no conflicts", outcome)
	}
	if _, err := os.Stat(filepath.Join(orderWT, "zoom.swift")); err != nil {
		t.Fatalf("merged file missing: %v", err)
	}
	if msg := gitOutputIn(t, orderWT, "log", "-1", "--format=%s"); msg != "merge order--a" {
		t.Fatalf("merge commit message = %q", msg)
	}

	// Merging again is a no-op.
	again, err := MergeBranch(context.Background(), orderWT, "order--a", "merge order--a")
	if err != nil || again.Head != outcome.Head {
		t.Fatalf("second merge = %+v, %v; want the same head", again, err)
	}
}

// TestMergeBranchConflictLeavesTheWorktreeAsItWas aborts a conflicting merge
// and names the conflicting files, so the driver can start a resolve.
func TestMergeBranchConflictLeavesTheWorktreeAsItWas(t *testing.T) {
	orderWT, subWT := mergeFixture(t)
	commitIn(t, orderWT, "README.md", "# order side\n", "docs: order side")
	commitIn(t, subWT, "README.md", "# agent side\n", "docs: agent side")
	commitIn(t, subWT, "zoom.swift", "let zoom = 2\n", "feat: add zoom")
	before := gitOutputIn(t, orderWT, "rev-parse", "HEAD")

	outcome, err := MergeBranch(context.Background(), orderWT, "order--a", "merge order--a")
	var conflict *MergeConflictError
	if !errors.As(err, &conflict) || conflict.Branch != "order--a" {
		t.Fatalf("err = %v, want a merge conflict on order--a", err)
	}
	if !reflect.DeepEqual(outcome.Conflicts, []string{"README.md"}) {
		t.Fatalf("conflicts = %v, want [README.md]", outcome.Conflicts)
	}
	if head := gitOutputIn(t, orderWT, "rev-parse", "HEAD"); head != before || outcome.Head != before {
		t.Fatalf("head = %s (outcome %s), want it left at %s", head, outcome.Head, before)
	}
	if status := gitOutputIn(t, orderWT, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree not clean after the aborted merge:\n%s", status)
	}
}

// TestMergeBranchNamesConflictingPathsAsTheyAre lists a conflicting path
// with a space and a non-ASCII letter whole and unquoted.
func TestMergeBranchNamesConflictingPathsAsTheyAre(t *testing.T) {
	orderWT, subWT := mergeFixture(t)
	const name = "read me ü.md"
	commitIn(t, orderWT, name, "# order side\n", "docs: order side")
	commitIn(t, subWT, name, "# agent side\n", "docs: agent side")

	outcome, err := MergeBranch(context.Background(), orderWT, "order--a", "merge order--a")
	var conflict *MergeConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a MergeConflictError", err)
	}
	if want := []string{name}; !reflect.DeepEqual(outcome.Conflicts, want) {
		t.Fatalf("conflicts = %q, want %q", outcome.Conflicts, want)
	}
}

// TestMergeBranchRefusesADirtyWorktree merges nothing into an order
// worktree with uncommitted changes, and names them: a merge commit would
// leave them out, half belonging to no commit.
func TestMergeBranchRefusesADirtyWorktree(t *testing.T) {
	orderWT, subWT := mergeFixture(t)
	commitIn(t, subWT, "zoom.swift", "let zoom = 2\n", "feat: add zoom")
	writeFile(t, filepath.Join(orderWT, "wip.swift"), "let wip = 1\n")
	before := gitOutputIn(t, orderWT, "rev-parse", "HEAD")

	_, err := MergeBranch(context.Background(), orderWT, "order--a", "merge order--a")
	if err == nil {
		t.Fatal("merged into a dirty worktree")
	}
	for _, want := range []string{"uncommitted changes", "wip.swift"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err, want)
		}
	}
	if head := gitOutputIn(t, orderWT, "rev-parse", "HEAD"); head != before {
		t.Fatalf("head moved to %s", head)
	}
}

// TestStatusListsUncommittedPaths lists the worktree's uncommitted and
// untracked paths, leaving out what CommitAll never commits, such as the
// settings link Create adds.
func TestStatusListsUncommittedPaths(t *testing.T) {
	skipWorktreeIntegrationShort(t)
	dir := setupTestRepo(t)
	writeFile(t, filepath.Join(dir, ".claude", "settings.local.json"), "{}")
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order--a", CreateOpts{Branch: "order--a"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	clean, err := app.Status("order--a")
	if err != nil || len(clean) != 0 {
		t.Fatalf("Status of a fresh worktree = %q, %v; want nothing", clean, err)
	}
	writeFile(t, filepath.Join(WorktreePath(dir, "order--a"), "wip file.swift"), "let wip = 1\n")
	dirty, err := app.Status("order--a")
	if err != nil || !reflect.DeepEqual(dirty, []string{"wip file.swift"}) {
		t.Fatalf("Status = %q, %v; want the new file", dirty, err)
	}
}

func TestMergeBranchUnknownBranch(t *testing.T) {
	orderWT, _ := mergeFixture(t)
	_, err := MergeBranch(context.Background(), orderWT, "order--ghost", "merge")
	var conflict *MergeConflictError
	if err == nil || errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a plain error naming the missing branch", err)
	}
}
