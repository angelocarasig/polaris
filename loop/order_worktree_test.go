package loop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/worktree"
)

// orderWorktreeEnv is a loop with fake runtime, worktree and tracker deps.
type orderWorktreeEnv struct {
	loop *Loop
	rt   *mockRuntime
	wt   *fakeWorktree
}

func newOrderWorktreeEnv(t *testing.T, cfg config.Config, orders ...Order) orderWorktreeEnv {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: orders}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	rt := newMockRuntime()
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "test", State: tracker.IssueTodo}}}},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	return orderWorktreeEnv{loop: l, rt: rt, wt: wt}
}

func (e orderWorktreeEnv) cycle(t *testing.T) {
	t.Helper()
	if err := e.loop.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
}

// stageCalls returns the dispatch requests for order stages, skipping the
// schedule.
func (e orderWorktreeEnv) stageCalls() []loopruntime.DispatchRequest {
	var calls []loopruntime.DispatchRequest
	for _, call := range e.rt.calls {
		if call.Skill != "schedule" {
			calls = append(calls, call)
		}
	}
	return calls
}

func TestStageWithChangesCommitsAndGoesToReviewInEveryMode(t *testing.T) {
	for _, mode := range []string{"auto", "supervised"} {
		t.Run(mode, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Mode = mode
			env := newOrderWorktreeEnv(t, cfg, testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
			env.wt.dirty = map[string]bool{"42": true}

			env.cycle(t)
			env.rt.sessions[0].complete("completed")
			env.cycle(t)

			if len(env.loop.cooks.pendingReview) != 0 {
				t.Fatalf("pending reviews = %d, want no per-stage review", len(env.loop.cooks.pendingReview))
			}
			if got := env.wt.commits["42"]; len(got) != 1 || got[0] != "polaris(42): execute" {
				t.Fatalf("commits = %#v, want one stage commit", got)
			}
			order := env.loop.canonical.Orders["42"]
			if order.Status != state.OrderInReview {
				t.Fatalf("order status = %q, want in_review", order.Status)
			}
			if order.Delivery.HeadSHA != "42-sha-1" || order.Delivery.BaseSHA != "42-sha-0" {
				t.Fatalf("delivery = %+v, want head 42-sha-1 on base 42-sha-0", *order.Delivery)
			}
		})
	}
}

func TestOrderWithoutChangesCompletesWithoutReview(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "review", "review", "claude", "claude-opus-5-5"))

	env.cycle(t)
	env.rt.sessions[0].complete("completed")
	env.cycle(t)

	order := env.loop.canonical.Orders["42"]
	if order.Status != state.OrderCompleted {
		t.Fatalf("order status = %q, want completed", order.Status)
	}
	if order.Delivery == nil || order.Delivery.HeadSHA != order.Delivery.BaseSHA {
		t.Fatalf("delivery = %+v, want head equal to base", order.Delivery)
	}
	if len(env.wt.commits["42"]) != 0 {
		t.Fatalf("commits = %#v, want none", env.wt.commits["42"])
	}
	if len(env.loop.cooks.pendingReview) != 0 {
		t.Fatalf("pending reviews = %d, want none", len(env.loop.cooks.pendingReview))
	}
	// Nothing to keep: the worktree and the branch both go.
	// The branch is deleted by its exact name, never by Cleanup's guess.
	if len(env.wt.cleaned) != 1 || env.wt.cleaned[0] != "42" || !env.wt.cleanupOpts[0].KeepBranch {
		t.Fatalf("cleanups = %#v %+v, want the order worktree removed with KeepBranch", env.wt.cleaned, env.wt.cleanupOpts)
	}
	if len(env.wt.deletedBranches) != 1 || env.wt.deletedBranches[0] != order.Delivery.Branch {
		t.Fatalf("deleted branches = %#v, want only %s", env.wt.deletedBranches, order.Delivery.Branch)
	}
	if env.wt.branches[order.Delivery.Branch] {
		t.Fatalf("branch %s still exists", order.Delivery.Branch)
	}
}

func TestOrderWithChangesKeepsWorktreeAndBranch(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.wt.dirty = map[string]bool{"42": true}

	env.cycle(t)
	env.rt.sessions[0].complete("completed")
	env.cycle(t)

	order := env.loop.canonical.Orders["42"]
	if order.Status != state.OrderInReview {
		t.Fatalf("order status = %q, want in_review", order.Status)
	}
	if len(env.wt.cleaned) != 0 || !env.wt.branches[order.Delivery.Branch] {
		t.Fatalf("cleanups = %#v, branches = %#v, want the worktree and branch kept", env.wt.cleaned, env.wt.branches)
	}
}

func TestFailedStageKeepsOrderBranch(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))

	env.cycle(t)
	env.rt.sessions[0].complete("failed")
	env.cycle(t)

	if got := env.loop.canonical.Orders["42"].Status; got != state.OrderFailed {
		t.Fatalf("order status = %q, want failed", got)
	}
	if len(env.wt.cleaned) != 1 || env.wt.cleaned[0] != "42" {
		t.Fatalf("cleaned = %#v, want the order worktree", env.wt.cleaned)
	}
	if opts := env.wt.cleanupOpts[0]; !opts.KeepBranch {
		t.Fatalf("cleanup opts = %+v, want KeepBranch", opts)
	}
	if got := env.loop.canonical.Orders["42"].Delivery.Branch; got != "polaris/42" {
		t.Fatalf("delivery branch = %q, want polaris/42", got)
	}
}

func TestDispatchFailureKeepsOrderBranch(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.rt.dispatchErr = os.ErrPermission

	env.cycle(t)

	if len(env.wt.cleanupOpts) != 1 || !env.wt.cleanupOpts[0].KeepBranch {
		t.Fatalf("cleanup opts = %+v, want one cleanup with KeepBranch", env.wt.cleanupOpts)
	}
}

func TestSecondStageReusesOrderBranch(t *testing.T) {
	order := testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")
	order.Title = "Two stages"
	order.Stages = append(order.Stages, Stage{TaskKey: "review", Skill: "review", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending})
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)
	env.wt.dirty = map[string]bool{"42": true}

	env.cycle(t)
	env.rt.sessions[0].complete("completed")
	env.cycle(t)

	calls := env.stageCalls()
	if len(calls) != 2 {
		t.Fatalf("stage dispatches = %d, want 2", len(calls))
	}
	if calls[0].WorktreePath != calls[1].WorktreePath {
		t.Fatalf("stage worktrees differ: %q and %q", calls[0].WorktreePath, calls[1].WorktreePath)
	}
	// Stage 2 is a fresh attempt, not a resumed one.
	if calls[1].RetryCount != 0 || strings.Contains(calls[1].Prompt, "You are resuming work") {
		t.Fatalf("stage 2 prompt carries a resume hint: %q", calls[1].Prompt)
	}
	if got := env.loop.canonical.Orders["42"].Delivery; got.Branch != "polaris/42-two-stages" || got.BaseSHA != "42-sha-0" {
		t.Fatalf("delivery = %+v, want the first dispatch's branch and base", *got)
	}
}

func TestOrderBranchUsesTrackerKey(t *testing.T) {
	order := testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")
	order.Title = "Fix login"
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)
	if err := env.loop.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	node := env.loop.canonical.Orders["42"]
	node.Delivery = &state.OrderDeliveryNode{Tracker: state.TrackerRef{Provider: "linear", ID: "abc", Key: "ENG-7"}}
	env.loop.canonical.Orders["42"] = node

	env.cycle(t)

	if got := env.wt.createOpts[0].Branch; got != "eng-7-fix-login" {
		t.Fatalf("branch = %q, want eng-7-fix-login", got)
	}
	if got := env.loop.canonical.Orders["42"].Delivery; got.Branch != "eng-7-fix-login" || got.Tracker.Key != "ENG-7" {
		t.Fatalf("delivery = %+v, want the branch with the tracker ref kept", *got)
	}
}

func TestFirstDispatchSkipsBranchLeftByEarlierOrder(t *testing.T) {
	// An earlier order with the same ID leaked its branch and its worktree.
	order := testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")
	order.Title = "Fix login"
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)
	env.wt.root = env.loop.projectDir
	env.wt.branches = map[string]bool{"polaris/42-fix-login": true, "polaris/42-fix-login-2": true}
	stale := worktree.WorktreePath(env.loop.projectDir, "42")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatalf("mkdir stale worktree: %v", err)
	}

	env.cycle(t)

	if len(env.wt.removed) != 1 || env.wt.removed[0] != "42" || len(env.wt.cleaned) != 0 {
		t.Fatalf("removed = %#v, cleaned = %#v, want the stale worktree removed without force", env.wt.removed, env.wt.cleaned)
	}
	if len(env.wt.createOpts) != 1 || env.wt.createOpts[0].Branch != "polaris/42-fix-login-3" {
		t.Fatalf("create opts = %+v, want a fresh worktree on polaris/42-fix-login-3", env.wt.createOpts)
	}
	if got := env.loop.canonical.Orders["42"].Delivery.Branch; got != "polaris/42-fix-login-3" {
		t.Fatalf("delivery branch = %q, want polaris/42-fix-login-3", got)
	}
	if !env.wt.branches["polaris/42-fix-login"] || !env.wt.branches["polaris/42-fix-login-2"] {
		t.Fatalf("branches = %#v, want the earlier orders' branches kept", env.wt.branches)
	}
}

func TestFirstDispatchFailsOnStaleWorktreeWithLocalChanges(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.wt.root = env.loop.projectDir
	env.wt.removeErr = errors.New("contains modified or untracked files")
	stale := worktree.WorktreePath(env.loop.projectDir, "42")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatalf("mkdir stale worktree: %v", err)
	}

	err := env.loop.Cycle(context.Background())
	if err == nil || !strings.Contains(err.Error(), "worktree 42 already exists with local changes; remove it or requeue") {
		t.Fatalf("cycle error = %v, want the local-changes error", err)
	}
	if len(env.wt.cleaned) != 0 || len(env.wt.created) != 0 || len(env.stageCalls()) != 0 {
		t.Fatalf("cleaned = %#v, created = %#v, dispatches = %d: want nothing touched", env.wt.cleaned, env.wt.created, len(env.stageCalls()))
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("stale worktree gone: %v", err)
	}
}

func TestFirstDispatchLeavesAdoptedWorktreeAlone(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig())
	env.loop.cooks.adoptedTargets["42"] = "adopted-session"
	if err := env.loop.checkWorktreeFree(orderWorktreeName("42")); err == nil ||
		!strings.Contains(err.Error(), "already in use by adopted session adopted-session") {
		t.Fatalf("checkWorktreeFree = %v, want the adopted session reported", err)
	}
	if err := env.loop.checkWorktreeFree(orderWorktreeName("43")); err != nil {
		t.Fatalf("checkWorktreeFree(43) = %v, want free", err)
	}
}

func TestFirstDispatchSuffixStaysWithinBranchCap(t *testing.T) {
	// Two order IDs whose branch names share all their characters up to the
	// length cap.
	long := strings.Repeat("a", 50)
	first := testOrder(long+"-one", "execute", "execute", "claude", "claude-opus-5-5")
	second := testOrder(long+"-two", "execute", "execute", "claude", "claude-opus-5-5")
	base := orderBranchName(first.ID, "", first.Title)
	if base != orderBranchName(second.ID, "", second.Title) {
		t.Fatalf("test needs colliding branch names, got %q", base)
	}
	cfg := config.DefaultConfig()
	cfg.Concurrency.MaxConcurrency = 2
	env := newOrderWorktreeEnv(t, cfg, first, second)

	env.cycle(t)

	if len(env.wt.createOpts) != 2 {
		t.Fatalf("create opts = %+v, want two worktrees", env.wt.createOpts)
	}
	got := []string{env.wt.createOpts[0].Branch, env.wt.createOpts[1].Branch}
	if got[0] != base {
		t.Fatalf("first branch = %q, want %q", got[0], base)
	}
	if got[1] == base || !strings.HasSuffix(got[1], "-2") || len(got[1]) > orderBranchMaxLen {
		t.Fatalf("second branch = %q (%d characters), want a -2 suffix within %d", got[1], len(got[1]), orderBranchMaxLen)
	}
	for _, id := range []string{first.ID, second.ID} {
		if env.loop.canonical.Orders[id].Delivery == nil {
			t.Fatalf("order %s has no delivery", id)
		}
	}
	if env.loop.canonical.Orders[first.ID].Delivery.Branch == env.loop.canonical.Orders[second.ID].Delivery.Branch {
		t.Fatal("two orders share one branch")
	}
}

func TestReducerAddedStageGetsRoutingDefaultsAtDispatch(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Routing.Defaults.Provider = "codex"
	cfg.Routing.Defaults.Model = "gpt-default"
	env := newOrderWorktreeEnv(t, cfg, Order{
		ID:     "42",
		Status: OrderStatusActive,
		Stages: []Stage{{TaskKey: "execute", Skill: "execute", Status: StageStatusPending}},
	})

	env.cycle(t)

	calls := env.stageCalls()
	if len(calls) != 1 {
		t.Fatalf("stage dispatches = %d, want 1", len(calls))
	}
	if calls[0].Provider != "codex" || calls[0].Model != "gpt-default" {
		t.Fatalf("routing = %s/%s, want codex/gpt-default", calls[0].Provider, calls[0].Model)
	}
	if cook := env.loop.cooks.activeCooksByOrder["42"]; cook.stage.Provider != "codex" || cook.stage.Model != "gpt-default" {
		t.Fatalf("cook stage routing = %s/%s, want codex/gpt-default", cook.stage.Provider, cook.stage.Model)
	}
}

func TestDeliveryStageRunsOnProcessRuntime(t *testing.T) {
	order := testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")
	order.Stages[0].Runtime = "sprites"
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)

	env.cycle(t)

	calls := env.stageCalls()
	if len(calls) != 1 || calls[0].Runtime != "process" {
		t.Fatalf("stage dispatches = %+v, want one on the process runtime", calls)
	}
}

func TestRemoteBranchSyncFailsStage(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.wt.dirty = map[string]bool{"42": true}

	env.cycle(t)
	session := env.rt.sessions[0]
	sessionDir := filepath.Join(env.loop.runtimeDir, "sessions", session.ID())
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir session: %v", err)
	}
	spawn := `{"sync":{"type":"` + loopruntime.SyncResultTypeBranch + `","branch":"sprites/42"}}`
	if err := os.WriteFile(filepath.Join(sessionDir, "spawn.json"), []byte(spawn), 0o644); err != nil {
		t.Fatalf("write spawn metadata: %v", err)
	}
	session.complete("completed")
	env.cycle(t)

	order := env.loop.canonical.Orders["42"]
	if order.Status != state.OrderFailed {
		t.Fatalf("order status = %q, want failed", order.Status)
	}
	attempts := order.Stages[0].Attempts
	if len(attempts) == 0 || attempts[len(attempts)-1].Error != errSpritesDelivery {
		t.Fatalf("attempts = %+v, want the last one failed with %q", attempts, errSpritesDelivery)
	}
	if got := env.wt.commits["42"]; len(got) != 0 {
		t.Fatalf("commits = %#v, want none for a remote-branch session", got)
	}
}

func TestCommitFailureFailsStage(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.wt.commitErr = os.ErrPermission

	env.cycle(t)
	env.rt.sessions[0].complete("completed")
	env.cycle(t)

	if got := env.loop.canonical.Orders["42"].Status; got != state.OrderFailed {
		t.Fatalf("order status = %q, want failed", got)
	}
	if len(env.wt.cleanupOpts) != 1 || env.wt.cleanupOpts[0] != (worktree.CleanupOpts{Force: true, KeepBranch: true}) {
		t.Fatalf("cleanup opts = %+v, want one forced cleanup keeping the branch", env.wt.cleanupOpts)
	}
}
