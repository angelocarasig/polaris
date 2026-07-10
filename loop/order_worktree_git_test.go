package loop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/worktree"
)

// These tests run the loop against the real worktree package, so a cleanup
// that guesses the branch from the worktree name shows up as a deleted decoy.

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newGitOrderRepo returns a git repo on main with one commit and decoy
// branches named the way worktree.App.Cleanup guesses an order's branch.
func newGitOrderRepo(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping git-backed loop test in -short mode")
	}
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q", "-b", "main")
	runGitTest(t, dir, "config", "user.email", "test@test.com")
	runGitTest(t, dir, "config", "user.name", "Test")
	runGitTest(t, dir, "config", "gc.auto", "0")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGitTest(t, dir, "add", "README.md")
	runGitTest(t, dir, "commit", "-q", "-m", "Initial commit")
	runGitTest(t, dir, "branch", "42")
	runGitTest(t, dir, "branch", "polaris/42")
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", dir, "worktree", "prune", "--expire", "now").Run()
	})
	return dir
}

func newGitOrderLoop(t *testing.T, dir string, wt WorktreeManager) (*Loop, *mockRuntime) {
	t.Helper()
	runtimeDir := paths.New(dir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	order := testOrder("42", "review", "review", "claude", "claude-opus-5-5")
	order.Title = "Check"
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{order}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	rt := newMockRuntime()
	l := New(dir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	return l, rt
}

func assertBranches(t *testing.T, app *worktree.App, gone string, kept ...string) {
	t.Helper()
	if app.BranchExists(gone) {
		t.Fatalf("branch %s still exists", gone)
	}
	for _, branch := range kept {
		if !app.BranchExists(branch) {
			t.Fatalf("branch %s was deleted", branch)
		}
	}
}

func TestUnchangedOrderCleanupDeletesOnlyTheOrderBranch(t *testing.T) {
	dir := newGitOrderRepo(t)
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, rt := newGitOrderLoop(t, dir, app)

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("dispatch cycle: %v", err)
	}
	if !app.BranchExists("polaris/42-check") {
		t.Fatal("order branch polaris/42-check was not created")
	}
	rt.sessions[0].complete("completed")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}

	if got := l.canonical.Orders["42"].Status; got != state.OrderCompleted {
		t.Fatalf("order status = %q, want completed", got)
	}
	if _, err := os.Stat(worktree.WorktreePath(dir, "42")); !os.IsNotExist(err) {
		t.Fatalf("order worktree still exists: %v", err)
	}
	assertBranches(t, app, "polaris/42-check", "42", "polaris/42", "main")
}

// headFailWorktree is the real worktree package with an unreadable head, so
// recording the order branch fails after the worktree is created.
type headFailWorktree struct{ *worktree.App }

func (headFailWorktree) Head(string) (string, error) { return "", errors.New("head unreadable") }

func TestRecordBranchFailureRollbackDeletesOnlyTheNewBranch(t *testing.T) {
	dir := newGitOrderRepo(t)
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, _ := newGitOrderLoop(t, dir, headFailWorktree{app})

	err := l.Cycle(context.Background())
	if err == nil || !strings.Contains(err.Error(), "head unreadable") {
		t.Fatalf("cycle error = %v, want the head failure", err)
	}
	if _, err := os.Stat(worktree.WorktreePath(dir, "42")); !os.IsNotExist(err) {
		t.Fatalf("rolled-back worktree still exists: %v", err)
	}
	assertBranches(t, app, "polaris/42-check", "42", "polaris/42", "main")
}

// commitFile writes name in dir and commits it there.
func commitFile(t *testing.T, dir, name, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(message+"\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	runGitTest(t, dir, "add", name)
	runGitTest(t, dir, "commit", "-q", "-m", message)
	return runGitTest(t, dir, "rev-parse", "HEAD")
}

// TestStageThatRebasesRecordsNewBase checks that when an agent rebases the
// order branch onto a moved base inside a stage (as resolve does), the
// completed stage records the merge base as Delivery.BaseSHA, and the
// review diff shows only the branch's own changes, not main's.
func TestStageThatRebasesRecordsNewBase(t *testing.T) {
	dir := newGitOrderRepo(t)
	oldBase := runGitTest(t, dir, "rev-parse", "main")
	runGitTest(t, dir, "update-ref", "refs/remotes/origin/main", oldBase)
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, rt := newGitOrderLoop(t, dir, app)

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("dispatch cycle: %v", err)
	}
	if got := l.canonical.Orders["42"].Delivery.BaseSHA; got != oldBase {
		t.Fatalf("base at dispatch = %s, want %s", got, oldBase)
	}

	// Inside the stage: the agent commits, main moves on the remote, and the
	// agent rebases the branch onto it.
	wtPath := worktree.WorktreePath(dir, "42")
	commitFile(t, wtPath, "order.txt", "order change")
	newBase := commitFile(t, dir, "main.txt", "main change")
	runGitTest(t, dir, "update-ref", "refs/remotes/origin/main", newBase)
	runGitTest(t, wtPath, "rebase", "-q", "origin/main")

	rt.sessions[0].complete("completed")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}

	order := l.canonical.Orders["42"]
	head := runGitTest(t, wtPath, "rev-parse", "HEAD")
	if order.Delivery.BaseSHA != newBase || order.Delivery.HeadSHA != head {
		t.Fatalf("delivery = %+v, want base %s head %s", *order.Delivery, newBase, head)
	}
	if order.Status != state.OrderInReview {
		t.Fatalf("order status = %q, want in_review: the rebased branch still has changes", order.Status)
	}
	result, err := worktree.DiffWorktree(context.Background(), wtPath, order.Delivery.BaseSHA)
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	if !strings.Contains(result.Diff, "b/order.txt") || strings.Contains(result.Diff, "main.txt") {
		t.Fatalf("review diff = %q, want only order.txt", result.Diff)
	}
}

// TestStageBaseIgnoresBaseBehindRecorded checks that a branch cut from a
// local main ahead of the remote keeps its recorded base: the remote's
// older merge base would count local main's commits as the order's.
func TestStageBaseIgnoresBaseBehindRecorded(t *testing.T) {
	dir := newGitOrderRepo(t)
	remoteBase := runGitTest(t, dir, "rev-parse", "main")
	runGitTest(t, dir, "update-ref", "refs/remotes/origin/main", remoteBase)
	localBase := commitFile(t, dir, "local.txt", "unpushed main change")
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, rt := newGitOrderLoop(t, dir, app)

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("dispatch cycle: %v", err)
	}
	rt.sessions[0].complete("completed")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}

	order := l.canonical.Orders["42"]
	if order.Delivery.BaseSHA != localBase {
		t.Fatalf("base = %s, want the recorded %s", order.Delivery.BaseSHA, localBase)
	}
	if order.Status != state.OrderCompleted {
		t.Fatalf("order status = %q, want completed: the order changed nothing", order.Status)
	}
}

func TestStaleWorktreeWithLocalChangesFailsDispatch(t *testing.T) {
	dir := newGitOrderRepo(t)
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	// An earlier order left worktree 42 with uncommitted work.
	if err := app.Create("42", worktree.CreateOpts{Branch: "polaris/42-old"}); err != nil {
		t.Fatalf("create stale worktree: %v", err)
	}
	stale := worktree.WorktreePath(dir, "42")
	if err := os.WriteFile(filepath.Join(stale, "README.md"), []byte("unsaved work\n"), 0o644); err != nil {
		t.Fatalf("edit stale worktree: %v", err)
	}
	l, rt := newGitOrderLoop(t, dir, app)

	err := l.Cycle(context.Background())
	if err == nil || !strings.Contains(err.Error(), "worktree 42 already exists with local changes; remove it or requeue") {
		t.Fatalf("cycle error = %v, want the local-changes error", err)
	}
	if len(rt.calls) != 0 {
		t.Fatalf("dispatches = %d, want none", len(rt.calls))
	}
	data, err := os.ReadFile(filepath.Join(stale, "README.md"))
	if err != nil || string(data) != "unsaved work\n" {
		t.Fatalf("stale worktree work = %q, %v; want it untouched", data, err)
	}
	assertBranches(t, app, "polaris/42-check", "polaris/42-old", "42", "polaris/42")
}
