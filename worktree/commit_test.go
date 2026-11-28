package worktree

import (
	"context"
	"errors"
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

// A project that gitignores every dot-folder ignores all of .polaris. git add
// then refused the runtime excludes and failed the commit stage, though it
// had staged the work.
func TestCommitAllWhenProjectIgnoresPolarisDir(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	writeFile(t, filepath.Join(dir, ".gitignore"), "/.*/\n!/.github/\n")
	runGitIn(t, dir, "add", ".gitignore")
	runGitIn(t, dir, "commit", "-q", "-m", "ignore dot folders")
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-6", CreateOpts{Branch: "polaris/order-6"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-6")
	for _, path := range []string{
		".polaris/state/orders.json",
		".polaris/proof/flows/settings.txt",
		".claude/worktrees/agent/file.txt",
	} {
		writeFile(t, filepath.Join(wtPath, path), "ignored")
	}
	writeFile(t, filepath.Join(wtPath, "work.txt"), "work")

	if _, err := app.CommitAll("order-6", "chore: execute stage for order-6"); err != nil {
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

// rebaseFixture returns a repo whose order-8 worktree has one commit on
// polaris/order-8, and whose main then gains a commit writing mainFile.
func rebaseFixture(t *testing.T, mainFile string) (*App, string, string) {
	t.Helper()
	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-8", CreateOpts{Branch: "polaris/order-8"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wtPath := WorktreePath(dir, "order-8")
	writeFile(t, filepath.Join(wtPath, "shared.txt"), "order\n")
	if _, err := app.CommitAll("order-8", "polaris(order-8): execute"); err != nil {
		t.Fatalf("CommitAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, mainFile), "main\n")
	runGitIn(t, dir, "add", mainFile)
	runGitIn(t, dir, "commit", "-q", "-m", "main moved")
	return app, wtPath, gitOutputIn(t, dir, "rev-parse", "main")
}

func TestRebaseOntoNewMain(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "other.txt")
	before := gitOutputIn(t, wtPath, "rev-parse", "HEAD")
	result, err := app.Rebase(context.Background(), "order-8", mainSHA)
	if err != nil {
		t.Fatalf("Rebase: %v", err)
	}
	if got := gitOutputIn(t, wtPath, "rev-parse", "HEAD"); result.Head != got || result.Before != before {
		t.Fatalf("Rebase = %+v, want before %s head %s", result, before, got)
	}
	if got := gitOutputIn(t, wtPath, "rev-parse", "HEAD~1"); got != mainSHA {
		t.Fatalf("rebased commit's parent = %s, want main %s", got, mainSHA)
	}
	if !fileExists(filepath.Join(wtPath, "other.txt")) || !fileExists(filepath.Join(wtPath, "shared.txt")) {
		t.Fatal("rebased worktree is missing main's file or the order's file")
	}
}

func TestRebaseConflictAbortsAndKeepsBranch(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "shared.txt")
	before := gitOutputIn(t, wtPath, "rev-parse", "HEAD")
	_, err := app.Rebase(context.Background(), "order-8", mainSHA)
	var conflict *MergeConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("Rebase err = %v, want *MergeConflictError", err)
	}
	if conflict.Branch != "polaris/order-8" {
		t.Fatalf("conflict branch = %q", conflict.Branch)
	}
	if got := gitOutputIn(t, wtPath, "rev-parse", "HEAD"); got != before {
		t.Fatalf("HEAD after aborted rebase = %s, want %s", got, before)
	}
	if got := gitOutputIn(t, wtPath, "status", "--porcelain"); got != "" {
		t.Fatalf("worktree not clean after abort: %q", got)
	}
	if app.rebaseInProgress(wtPath) {
		t.Fatal("rebase still in progress after abort")
	}
}

func TestRebaseWithLocalChangesFailsWithoutConflict(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "other.txt")
	writeFile(t, filepath.Join(wtPath, "shared.txt"), "uncommitted\n")
	_, err := app.Rebase(context.Background(), "order-8", mainSHA)
	var conflict *MergeConflictError
	if err == nil || errors.As(err, &conflict) {
		t.Fatalf("Rebase err = %v, want a plain error", err)
	}
}

// TestRebaseAbortsLeftoverRebase leaves a rebase stopped half-way, as an
// interrupted run would: the next Rebase aborts it and succeeds instead of
// reporting a conflict.
func TestRebaseAbortsLeftoverRebase(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "other.txt")
	before := gitOutputIn(t, wtPath, "rev-parse", "HEAD")
	stop := exec.Command("git", "rebase", "--exec", "false", mainSHA)
	stop.Dir = wtPath
	if out, err := stop.CombinedOutput(); err == nil {
		t.Fatalf("rebase with a failing exec succeeded:\n%s", out)
	}
	if !app.rebaseInProgress(wtPath) {
		t.Fatal("fixture left no rebase in progress")
	}

	result, err := app.Rebase(context.Background(), "order-8", mainSHA)
	if err != nil {
		t.Fatalf("Rebase after leftover: %v", err)
	}
	if result.Before != before {
		t.Fatalf("Before = %s, want the branch head %s from before the leftover", result.Before, before)
	}
	if got := gitOutputIn(t, wtPath, "rev-parse", "HEAD~1"); got != mainSHA {
		t.Fatalf("rebased commit's parent = %s, want main %s", got, mainSHA)
	}
	if app.rebaseInProgress(wtPath) {
		t.Fatal("rebase still in progress")
	}
}

func TestRebaseStopsWhenContextEnds(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "shared.txt")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := app.Rebase(ctx, "order-8", mainSHA)
	var conflict *MergeConflictError
	if !errors.Is(err, context.Canceled) || errors.As(err, &conflict) {
		t.Fatalf("Rebase err = %v, want context.Canceled and no conflict", err)
	}
	if app.rebaseInProgress(wtPath) {
		t.Fatal("rebase left in progress after ctx ended")
	}
}

func TestRebaseRejectsBadTargets(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app := &App{Root: setupTestRepo(t), Quiet: true}
	if _, err := app.Rebase(context.Background(), "missing", "main"); err == nil {
		t.Fatal("Rebase of a missing worktree returned no error")
	}
	if _, err := app.Rebase(context.Background(), "missing", "--exec=x"); err == nil || !strings.Contains(err.Error(), "dash") {
		t.Fatalf("Rebase onto a flag = %v, want a dash error", err)
	}
}

func TestMergeBaseFollowsRebase(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, wtPath, mainSHA := rebaseFixture(t, "other.txt")
	oldBase := gitOutputIn(t, wtPath, "rev-parse", "HEAD~1")
	if got, err := app.MergeBase("order-8", "refs/heads/main"); err != nil || got != oldBase {
		t.Fatalf("MergeBase before rebase = %q, %v; want %s", got, err, oldBase)
	}
	if _, err := app.Rebase(context.Background(), "order-8", mainSHA); err != nil {
		t.Fatalf("Rebase: %v", err)
	}
	if got, err := app.MergeBase("order-8", "refs/heads/main"); err != nil || got != mainSHA {
		t.Fatalf("MergeBase after rebase = %q, %v; want %s", got, err, mainSHA)
	}
	if ok, err := app.IsAncestor("order-8", oldBase, mainSHA); err != nil || !ok {
		t.Fatalf("IsAncestor(old, new) = %v, %v; want true", ok, err)
	}
	if ok, err := app.IsAncestor("order-8", mainSHA, oldBase); err != nil || ok {
		t.Fatalf("IsAncestor(new, old) = %v, %v; want false", ok, err)
	}
}

func TestMergeBaseRejectsBadInput(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	app, _, mainSHA := rebaseFixture(t, "other.txt")
	if _, err := app.MergeBase("order-8", "refs/remotes/origin/main"); err == nil {
		t.Fatal("MergeBase with a missing upstream returned no error")
	}
	if _, err := app.MergeBase("order-8", "--output=x"); err == nil {
		t.Fatal("MergeBase with an option-like upstream returned no error")
	}
	if _, err := app.IsAncestor("order-8", "--output=x", mainSHA); !errors.Is(err, ErrInvalidBaseSHA) {
		t.Fatalf("IsAncestor with an option-like commit = %v, want ErrInvalidBaseSHA", err)
	}
}

// TestPatchesLandedComparesPatchesNotSHAs counts a sub-branch landed once
// each of its commits is on the order branch or main by patch, though
// cherry-picked under another SHA, and not while one commit is on neither.
func TestPatchesLandedComparesPatchesNotSHAs(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	commit := func(file, msg string) string {
		writeFile(t, filepath.Join(dir, file), msg+"\n")
		runGitIn(t, dir, "add", file)
		runGitIn(t, dir, "commit", "-q", "-m", msg)
		return gitOutputIn(t, dir, "rev-parse", "HEAD")
	}
	runGitIn(t, dir, "checkout", "-q", "-b", "order")
	commit("order.txt", "order work")
	runGitIn(t, dir, "checkout", "-q", "-b", "order--tester")
	toOrder := commit("tester.txt", "tester work")
	toMain := commit("fix.txt", "tester fix")
	runGitIn(t, dir, "checkout", "-q", "order")
	runGitIn(t, dir, "cherry-pick", toOrder)
	runGitIn(t, dir, "checkout", "-q", "main")

	if landed, err := app.PatchesLanded("order--tester", "order"); err != nil || landed {
		t.Fatalf("PatchesLanded with one commit on neither = %v, %v; want false", landed, err)
	}
	runGitIn(t, dir, "cherry-pick", toMain)
	if landed, err := app.PatchesLanded("order--tester", "order"); err != nil || !landed {
		t.Fatalf("PatchesLanded with every commit on order or main = %v, %v; want true", landed, err)
	}
	if landed, err := app.PatchesLanded("order--tester"); err != nil || landed {
		t.Fatalf("PatchesLanded against main alone = %v, %v; want false: tester work is only on order", landed, err)
	}
	if _, err := app.PatchesLanded("missing"); err == nil {
		t.Fatal("PatchesLanded of a missing branch succeeded")
	}
}
