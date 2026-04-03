package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveRelocatesWorktreeAndRepairsMetadata(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	src := filepath.Join(dir, ".worktrees", "feat")
	runGitIn(t, dir, "worktree", "add", "-q", "-b", "feat", src)

	app := &App{Root: dir, Quiet: true}
	dest := WorktreePath(dir, "feat")
	if err := app.Move(src, dest); err != nil {
		t.Fatalf("Move: %v", err)
	}

	if fileExists(src) {
		t.Fatalf("source %s still exists after Move", src)
	}
	if !IsRealWorktree(dest) {
		t.Fatalf("destination %s is not a worktree", dest)
	}
	list := gitOutputIn(t, dir, "worktree", "list", "--porcelain")
	if strings.Contains(list, "prunable") {
		t.Fatalf("worktree list has prunable entries after Move:\n%s", list)
	}
	if !strings.Contains(list, canonicalPath(dest)) && !strings.Contains(list, dest) {
		t.Fatalf("worktree list does not mention %s:\n%s", dest, list)
	}
	if got := gitOutputIn(t, dest, "branch", "--show-current"); got != "feat" {
		t.Fatalf("branch in moved worktree = %q, want feat", got)
	}
	if !hasWorktreesRule([]byte(readString(t, filepath.Join(dir, ".polaris", ".gitignore")))) {
		t.Fatal("Move into .polaris/worktrees did not ensure the worktrees ignore rule")
	}
}

func TestMoveByName(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("feat"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	dest := WorktreePath(dir, "nested/feat")
	if err := app.Move("feat", dest); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if !IsRealWorktree(dest) {
		t.Fatalf("destination %s is not a worktree", dest)
	}
}

func TestMoveRejectsMissingSourceAndExistingDest(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}

	if err := app.Move(filepath.Join(dir, ".worktrees", "missing"), WorktreePath(dir, "missing")); err == nil {
		t.Fatal("Move of a missing worktree succeeded")
	}

	src := filepath.Join(dir, ".worktrees", "feat")
	runGitIn(t, dir, "worktree", "add", "-q", "-b", "feat", src)
	dest := WorktreePath(dir, "feat")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.Move(src, dest); err == nil {
		t.Fatal("Move onto an existing destination succeeded")
	}
	if !IsRealWorktree(src) {
		t.Fatal("failed Move disturbed the source worktree")
	}
}
