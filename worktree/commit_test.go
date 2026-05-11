package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateWithBranchChecksOutNamedBranch(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-1", CreateOpts{Branch: "polaris/order-1-fix-login"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-1")
	if got := gitOutputIn(t, wtPath, "branch", "--show-current"); got != "polaris/order-1-fix-login" {
		t.Fatalf("branch = %q, want polaris/order-1-fix-login", got)
	}
	if got := gitOutputIn(t, dir, "branch", "--list", "order-1"); got != "" {
		t.Fatalf("branch named after the worktree was created: %q", got)
	}
}

func TestCreateWithBranchReusesExistingBranch(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	runGitIn(t, dir, "branch", "polaris/order-2-resume")
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-2", CreateOpts{Branch: "polaris/order-2-resume"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := gitOutputIn(t, WorktreePath(dir, "order-2"), "branch", "--show-current"); got != "polaris/order-2-resume" {
		t.Fatalf("branch = %q, want polaris/order-2-resume", got)
	}
}

func TestCleanupKeepBranchKeepsUnmergedCommits(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-3", CreateOpts{Branch: "polaris/order-3"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-3")
	writeFile(t, filepath.Join(wtPath, "work.txt"), "work")
	if _, err := app.CommitAll("order-3", "polaris(order-3): execute"); err != nil {
		t.Fatalf("CommitAll: %v", err)
	}

	if err := app.Cleanup("order-3", CleanupOpts{KeepBranch: true}); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if fileExists(wtPath) {
		t.Fatal("worktree directory still exists")
	}
	if got := gitOutputIn(t, dir, "log", "--format=%s", "-1", "polaris/order-3"); got != "polaris(order-3): execute" {
		t.Fatalf("branch head subject = %q, want the stage commit", got)
	}
}

func TestCommitAllCommitsChangesAndReturnsHead(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	// A local settings file makes Create add the symlink CommitAll must skip.
	writeFile(t, filepath.Join(dir, ".claude", "settings.local.json"), "{}")
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-4", CreateOpts{Branch: "polaris/order-4"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-4")
	if _, err := os.Lstat(filepath.Join(wtPath, settingsSymlinkPath)); err != nil {
		t.Fatalf("settings symlink missing: %v", err)
	}
	base, err := app.Head("order-4")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}

	clean, err := app.CommitAll("order-4", "polaris(order-4): review")
	if err != nil {
		t.Fatalf("CommitAll clean: %v", err)
	}
	if clean != base {
		t.Fatalf("clean worktree head = %s, want base %s", clean, base)
	}

	writeFile(t, filepath.Join(wtPath, "new.txt"), "new")
	head, err := app.CommitAll("order-4", "polaris(order-4): execute")
	if err != nil {
		t.Fatalf("CommitAll dirty: %v", err)
	}
	if head == base {
		t.Fatal("dirty worktree made no commit")
	}
	if got := gitOutputIn(t, wtPath, "rev-parse", "HEAD"); got != head {
		t.Fatalf("returned head %s, worktree HEAD %s", head, got)
	}
	files := gitOutputIn(t, wtPath, "show", "--name-only", "--format=", "HEAD")
	if files != "new.txt" {
		t.Fatalf("committed files = %q, want only new.txt", files)
	}
	if strings.TrimSpace(gitOutputIn(t, wtPath, "status", "--porcelain", "--", "new.txt")) != "" {
		t.Fatal("new.txt left uncommitted")
	}
}

func TestCommitAllSkipsRuntimeDirectories(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-5", CreateOpts{Branch: "polaris/order-5"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-5")
	runtimeFiles := []string{
		".polaris/state/orders.json",
		".polaris/worktrees/nested/file.txt",
		".claude/worktrees/agent/file.txt",
	}
	for _, path := range runtimeFiles {
		writeFile(t, filepath.Join(wtPath, path), "runtime")
		// The project ignores none of them, so only the excludes keep them out.
		if exec.Command("git", "-C", wtPath, "check-ignore", "-q", path).Run() == nil {
			t.Fatalf("%s is gitignored in the test repo; the test proves nothing", path)
		}
	}
	writeFile(t, filepath.Join(wtPath, "work.txt"), "work")

	if _, err := app.CommitAll("order-5", "polaris(order-5): execute"); err != nil {
		t.Fatalf("CommitAll: %v", err)
	}
	if files := gitOutputIn(t, wtPath, "show", "--name-only", "--format=", "HEAD"); files != "work.txt" {
		t.Fatalf("committed files = %q, want only work.txt", files)
	}
}

func TestBranchExists(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	runGitIn(t, dir, "branch", "polaris/taken")
	app := &App{Root: dir, Quiet: true}
	if !app.BranchExists("polaris/taken") {
		t.Fatal("BranchExists(polaris/taken) = false, want true")
	}
	if app.BranchExists("polaris/free") {
		t.Fatal("BranchExists(polaris/free) = true, want false")
	}
}

func TestDeleteBranchDeletesExactlyTheNamedBranch(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	// Decoys named the way Cleanup's branch guess looks for them.
	runGitIn(t, dir, "branch", "order-6")
	runGitIn(t, dir, "branch", "polaris/order-6")
	if err := app.Create("order-6", CreateOpts{Branch: "polaris/order-6-real"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := app.Cleanup("order-6", CleanupOpts{Force: true, KeepBranch: true}); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if err := app.DeleteBranch("polaris/order-6-real"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if app.BranchExists("polaris/order-6-real") {
		t.Fatal("order branch still exists")
	}
	for _, decoy := range []string{"order-6", "polaris/order-6"} {
		if !app.BranchExists(decoy) {
			t.Fatalf("decoy branch %s was deleted", decoy)
		}
	}
	if err := app.DeleteBranch("polaris/order-6-real"); err != nil {
		t.Fatalf("DeleteBranch of a missing branch: %v", err)
	}
}

func TestRemoveWorktreeRefusesLocalChanges(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-7", CreateOpts{Branch: "polaris/order-7"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-7")
	writeFile(t, filepath.Join(wtPath, "README.md"), "edited")

	if err := app.RemoveWorktree("order-7"); err == nil {
		t.Fatal("RemoveWorktree removed a worktree with local changes")
	}
	if !fileExists(wtPath) {
		t.Fatal("worktree with local changes was removed")
	}

	runGitIn(t, wtPath, "checkout", "README.md")
	if err := app.RemoveWorktree("order-7"); err != nil {
		t.Fatalf("RemoveWorktree clean: %v", err)
	}
	if fileExists(wtPath) || !app.BranchExists("polaris/order-7") {
		t.Fatal("clean RemoveWorktree should remove the worktree and keep its branch")
	}
}

func TestHeadMissingWorktree(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app := &App{Root: setupTestRepo(t), Quiet: true}
	if _, err := app.Head("missing"); err == nil {
		t.Fatal("Head of a missing worktree returned no error")
	}
}
