package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/failure"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statusfile"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/worktree"
)

type fakeWorktree struct {
	created         []string
	cleaned         []string
	createErr       error
	createErrByName map[string]error
	createOpts      []worktree.CreateOpts
	cleanupOpts     []worktree.CleanupOpts
	// commits holds each worktree's commit messages, oldest first.
	commits map[string][]string
	// dirty names worktrees whose stages leave changes to commit. Other
	// worktrees have nothing to commit.
	dirty map[string]bool
	// dirtyFiles, when set for a dirty worktree, is what Status lists.
	dirtyFiles map[string][]string
	commitErr  error
	// sanitized records SanitizeMessages calls as "name@branch:exclude,...".
	sanitized []string
	// root, when set, makes Create add the worktree directory under it, so
	// later dispatches find the worktree and reuse it, and Cleanup remove it.
	root string
	// merged holds the commits IsAncestor reports as merged.
	merged map[string]bool
	// landed holds the branches PatchesLanded reports as landed.
	landed map[string]bool
	// branches holds the local branches that exist; Create adds its branch
	// and Cleanup without KeepBranch deletes it.
	branches       map[string]bool
	worktreeBranch map[string]string
	// deletedBranches and removed record DeleteBranch and RemoveWorktree
	// calls; removeErr makes RemoveWorktree fail.
	deletedBranches []string
	removed         []string
	removeErr       error
	// rebases records Rebase calls as "name@onto"; rebaseErr makes them
	// fail.
	rebases   []string
	rebaseErr error
}

func (f *fakeWorktree) Create(name string, opts ...worktree.CreateOpts) error {
	f.created = append(f.created, name)
	if len(opts) > 0 {
		f.createOpts = append(f.createOpts, opts[0])
	} else {
		f.createOpts = append(f.createOpts, worktree.CreateOpts{})
	}
	if f.createErrByName != nil {
		if err, ok := f.createErrByName[name]; ok {
			return err
		}
	}
	if f.createErr != nil {
		return f.createErr
	}
	if branch := f.createOpts[len(f.createOpts)-1].Branch; branch != "" {
		if f.branches == nil {
			f.branches = map[string]bool{}
		}
		if f.worktreeBranch == nil {
			f.worktreeBranch = map[string]string{}
		}
		f.branches[branch] = true
		f.worktreeBranch[name] = branch
	}
	if f.root != "" {
		return os.MkdirAll(worktree.WorktreePath(f.root, name), 0o755)
	}
	return nil
}

func (f *fakeWorktree) BranchExists(branch string) bool {
	return f.branches[branch]
}
func (f *fakeWorktree) Cleanup(name string, opts ...worktree.CleanupOpts) error {
	f.cleaned = append(f.cleaned, name)
	var o worktree.CleanupOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	f.cleanupOpts = append(f.cleanupOpts, o)
	if !o.KeepBranch {
		// Like worktree.App.Cleanup, guess the branch from the name: a
		// branch named like the worktree, then polaris/<name>, then the
		// checked-out one. Callers that must delete an exact branch use
		// DeleteBranch.
		switch {
		case f.branches[name]:
			delete(f.branches, name)
		case f.branches["polaris/"+name]:
			delete(f.branches, "polaris/"+name)
		default:
			delete(f.branches, f.worktreeBranch[name])
		}
	}
	if f.root != "" {
		return os.RemoveAll(worktree.WorktreePath(f.root, name))
	}
	return nil
}

func (f *fakeWorktree) DeleteBranch(branch string) error {
	f.deletedBranches = append(f.deletedBranches, branch)
	delete(f.branches, branch)
	return nil
}

// PatchesLanded reports the branches in landed as landed.
func (f *fakeWorktree) PatchesLanded(branch string, _ ...string) (bool, error) {
	return f.landed[branch], nil
}

func (f *fakeWorktree) RemoveWorktree(name string) error {
	f.removed = append(f.removed, name)
	if f.removeErr != nil {
		return f.removeErr
	}
	if f.root != "" {
		return os.RemoveAll(worktree.WorktreePath(f.root, name))
	}
	return nil
}

// Head returns a fake SHA that changes with each commit in the worktree.
func (f *fakeWorktree) Head(name string) (string, error) {
	return fmt.Sprintf("%s-sha-%d", name, len(f.commits[name])), nil
}

// Rebase records the rebase and fails with rebaseErr when set. It returns
// a head naming the worktree and target.
func (f *fakeWorktree) Rebase(_ context.Context, name, onto string) (worktree.RebaseResult, error) {
	f.rebases = append(f.rebases, name+"@"+onto)
	if f.rebaseErr != nil {
		return worktree.RebaseResult{}, f.rebaseErr
	}
	before, _ := f.Head(name)
	return worktree.RebaseResult{Before: before, Head: name + "-on-" + onto}, nil
}

// MergeBase fails: fake heads have no history, so stages report no base.
func (f *fakeWorktree) MergeBase(name, upstream string) (string, error) {
	return "", fmt.Errorf("merge base of %s and %s not found: fake worktree", name, upstream)
}

// IsAncestor reports the commits in merged as ancestors of any commit.
func (f *fakeWorktree) IsAncestor(_, ancestor, _ string) (bool, error) {
	return f.merged[ancestor], nil
}

// Status reports a dirty worktree as having one changed file.
func (f *fakeWorktree) Status(name string) ([]string, error) {
	if f.dirty[name] {
		if files, ok := f.dirtyFiles[name]; ok {
			return files, nil
		}
		return []string{"changed.swift"}, nil
	}
	return nil, nil
}

// SanitizeMessages records the call and reports no head, which callers
// read as "the head did not move".
func (f *fakeWorktree) SanitizeMessages(name, branch string, exclude ...string) (worktree.SanitizeResult, error) {
	f.sanitized = append(f.sanitized, name+"@"+branch+":"+strings.Join(exclude, ","))
	return worktree.SanitizeResult{}, nil
}

func (f *fakeWorktree) CommitAll(name, message string) (string, error) {
	if f.commitErr != nil {
		return "", f.commitErr
	}
	if f.dirty[name] {
		if f.commits == nil {
			f.commits = map[string][]string{}
		}
		f.commits[name] = append(f.commits[name], message)
	}
	return f.Head(name)
}

// fakeTracker records writes and holds no issues. Effect handlers call it
// from executor goroutines, so it locks.
type fakeTracker struct {
	mu          sync.Mutex
	transitions []string // "key:state"
	workpads    []string
	links       []string
	// creates records each Create; createErr fails them.
	creates   []tracker.CreateInput
	createErr error
}

// Create files a fake issue keyed "NEW-<n>", returning the first issue
// again for a repeated request ID.
func (f *fakeTracker) Create(_ context.Context, in tracker.CreateInput) (tracker.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return tracker.Issue{}, f.createErr
	}
	for i, prior := range f.creates {
		if in.RequestID != "" && prior.RequestID == in.RequestID {
			return fakeCreatedIssue(i, prior), nil
		}
	}
	f.creates = append(f.creates, in)
	return fakeCreatedIssue(len(f.creates)-1, in), nil
}

func fakeCreatedIssue(i int, in tracker.CreateInput) tracker.Issue {
	key := fmt.Sprintf("NEW-%d", i+1)
	return tracker.Issue{Key: key, ID: key, Title: in.Title, State: tracker.IssueTodo, URL: "https://tracker.test/" + key}
}

// createsSnapshot returns every distinct Create input.
func (f *fakeTracker) createsSnapshot() []tracker.CreateInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.creates)
}

func (f *fakeTracker) ListEligible(context.Context) ([]tracker.Issue, error) { return nil, nil }

func (f *fakeTracker) Get(context.Context, []string) ([]tracker.Issue, error) { return nil, nil }

func (f *fakeTracker) Transition(_ context.Context, ref tracker.Ref, state tracker.IssueState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.transitions = append(f.transitions, ref.Key+":"+string(state))
	return nil
}

func (f *fakeTracker) UpsertWorkpad(_ context.Context, ref tracker.Ref, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workpads = append(f.workpads, ref.Key)
	return nil
}

func (f *fakeTracker) AttachLink(_ context.Context, ref tracker.Ref, url, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.links = append(f.links, ref.Key+":"+url)
	return nil
}

// transitionsSnapshot returns every transition as "key:state".
func (f *fakeTracker) transitionsSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.transitions)
}

// doneCalls returns the keys of issues moved to done.
func (f *fakeTracker) doneCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keys []string
	for _, transition := range f.transitions {
		if key, ok := strings.CutSuffix(transition, ":"+string(tracker.IssueDone)); ok {
			keys = append(keys, key)
		}
	}
	return keys
}

type fakeMise struct {
	brief    mise.Brief
	warnings []string
	err      error
	results  []fakeMiseResult
	calls    int
}

func (f *fakeMise) Build(_ context.Context, _ mise.ActiveSummary, _ []mise.HistoryItem) (mise.Brief, []string, bool, error) {
	f.calls++
	if len(f.results) > 0 {
		index := f.calls - 1
		if index >= len(f.results) {
			index = len(f.results) - 1
		}
		current := f.results[index]
		return current.brief, current.warnings, false, current.err
	}
	return f.brief, f.warnings, false, f.err
}

type fakeMiseResult struct {
	brief    mise.Brief
	warnings []string
	err      error
}

type fakeMonitor struct{}

func (fakeMonitor) RunOnce(_ context.Context, _ []string) ([]monitor.SessionMeta, error) {
	return nil, nil
}

// writeTestOrders writes orders.json from an OrdersFile.
func writeTestOrders(t *testing.T, runtimeDir string, orders OrdersFile) string {
	t.Helper()
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	return ordersPath
}

// testOrder creates a single-stage active Order for test convenience.
func testOrder(id, taskKey, skill, provider, model string) Order {
	return Order{
		ID:     id,
		Status: OrderStatusActive,
		Stages: []Stage{{
			TaskKey:  taskKey,
			Skill:    skill,
			Provider: provider,
			Model:    model,
			Status:   StageStatusPending,
		}},
	}
}

func processSingleControlCommand(t *testing.T, commandJSON string) ControlAck {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	control := filepath.Join(runtimeDir, "control.ndjson")
	if err := os.WriteFile(control, []byte(commandJSON+"\n"), 0o644); err != nil {
		t.Fatalf("write control command: %v", err)
	}

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      func() time.Time { return time.Date(2026, 2, 22, 23, 0, 0, 0, time.UTC) },
	})
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("process commands: %v", err)
	}

	ackPath := filepath.Join(runtimeDir, "control-ack.ndjson")
	data, err := os.ReadFile(ackPath)
	if err != nil {
		t.Fatalf("read ack file: %v", err)
	}
	var ack ControlAck
	if err := json.Unmarshal(data[:len(data)-1], &ack); err != nil {
		t.Fatalf("parse ack: %v", err)
	}
	return ack
}

func assertFailureStateMessage(t *testing.T, message string) {
	t.Helper()
	isWordBoundary := func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}
	words := strings.FieldsFunc(strings.ToLower(message), isWordBoundary)
	for _, term := range []string{"must", "required", "requires", "expected"} {
		for _, word := range words {
			if word == term {
				t.Fatalf("message %q contains expectation-style term %q", message, term)
			}
		}
	}
}

func TestCycleSpawnsCookFromOrders(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := writeTestOrders(t, runtimeDir, orders)

	rt := newMockRuntime()
	wt := &fakeWorktree{}
	ar := &fakeTracker{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   wt,
		Tracker:    ar,
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	if len(rt.calls) != 1 {
		t.Fatalf("spawn calls = %d", len(rt.calls))
	}
	if len(wt.created) != 1 {
		t.Fatalf("worktree creates = %d", len(wt.created))
	}
}

// recordTestOrderBranch gives order id the delivery state its first dispatch
// records, as if an earlier stage had already run.
func recordTestOrderBranch(t *testing.T, l *Loop, id string) {
	t.Helper()
	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	order, ok := l.canonical.Orders[id]
	if !ok {
		t.Fatalf("order %q not in canonical state", id)
	}
	base := orderWorktreeName(id) + "-sha-0"
	order.Delivery = &state.OrderDeliveryNode{Branch: "polaris/" + id, BaseSHA: base, HeadSHA: base}
	l.canonical.Orders[id] = order
}

func TestCycleReusesExistingWorktree(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	existingWorktree := filepath.Join(projectDir, ".polaris", "worktrees", "42")
	if err := os.MkdirAll(existingWorktree, 0o755); err != nil {
		t.Fatalf("mkdir existing worktree: %v", err)
	}

	rt := newMockRuntime()
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	// The worktree is the order's own: its branch is already recorded.
	recordTestOrderBranch(t, l, "42")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	if len(wt.created) != 0 {
		t.Fatalf("expected no worktree create calls, got %d", len(wt.created))
	}
	if len(rt.calls) != 1 {
		t.Fatalf("spawn calls = %d", len(rt.calls))
	}
	if rt.calls[0].WorktreePath != existingWorktree {
		t.Fatalf("spawn worktree path = %q, want %q", rt.calls[0].WorktreePath, existingWorktree)
	}
}

func TestCycleIgnoresDuplicateWorktreeCreateError(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	existingWorktree := filepath.Join(projectDir, ".polaris", "worktrees", "42")
	rt := newMockRuntime()
	wt := &fakeWorktree{createErr: errors.New("worktree '42' already exists at " + existingWorktree)}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	if len(wt.created) != 1 {
		t.Fatalf("expected one create call, got %d", len(wt.created))
	}
	if len(rt.calls) != 1 {
		t.Fatalf("spawn calls = %d", len(rt.calls))
	}
}

func TestCycleSpawnFailureDoesNotCleanupReusedWorktree(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(projectDir, ".polaris", "worktrees", "42"), 0o755); err != nil {
		t.Fatalf("mkdir existing worktree: %v", err)
	}

	rt := newMockRuntime()
	rt.dispatchErr = errors.New("spawn failed")
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	// The worktree is the order's own: its branch is already recorded.
	recordTestOrderBranch(t, l, "42")

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	for _, name := range wt.cleaned {
		if name == "42" {
			t.Fatalf("expected no cleanup for reused worktree, got %#v", wt.cleaned)
		}
	}
	got, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(got.Orders) != 1 {
		t.Fatalf("orders count = %d, want 1", len(got.Orders))
	}
	if got.Orders[0].Status != OrderStatusFailed {
		t.Fatalf("order status = %q, want %q", got.Orders[0].Status, OrderStatusFailed)
	}
	if status := got.Orders[0].Stages[0].Status; status != StageStatusFailed {
		t.Fatalf("stage status = %q, want %q", status, StageStatusFailed)
	}
}

func TestCycleSpawnFailureCleansUpNewWorktree(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	rt := newMockRuntime()
	rt.dispatchErr = errors.New("spawn failed")
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	created42 := false
	for _, name := range wt.created {
		if name == "42" {
			created42 = true
			break
		}
	}
	if !created42 {
		t.Fatalf("expected create call for new worktree, got %#v", wt.created)
	}
	cleaned42 := false
	for _, name := range wt.cleaned {
		if name == "42" {
			cleaned42 = true
			break
		}
	}
	if !cleaned42 {
		t.Fatalf("expected cleanup for newly created worktree, got %#v", wt.cleaned)
	}
	got, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(got.Orders) != 1 {
		t.Fatalf("orders count = %d, want 1", len(got.Orders))
	}
	if got.Orders[0].Status != OrderStatusFailed {
		t.Fatalf("order status = %q, want %q", got.Orders[0].Status, OrderStatusFailed)
	}
	if status := got.Orders[0].Stages[0].Status; status != StageStatusFailed {
		t.Fatalf("stage status = %q, want %q", status, StageStatusFailed)
	}
}

func TestCycleDispatchFailureMarksStageFailed(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "42",
				Status: OrderStatusActive,
				Stages: []Stage{{
					TaskKey:  "execute",
					Skill:    "execute",
					Provider: "claude",
					Model:    "claude-opus-5-5",
					Runtime:  "sprites",
					Status:   StageStatusPending,
				}},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	spritesRT := newMockRuntime()
	spritesRT.dispatchErr = errors.New("sprites runtime unavailable")
	wt := &fakeWorktree{}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"sprites": spritesRT},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	got, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(got.Orders) != 1 {
		t.Fatalf("orders count = %d, want 1", len(got.Orders))
	}
	if got.Orders[0].Status != OrderStatusFailed {
		t.Fatalf("order status = %q, want %q", got.Orders[0].Status, OrderStatusFailed)
	}
	if status := got.Orders[0].Stages[0].Status; status != StageStatusFailed {
		t.Fatalf("stage status = %q, want %q", status, StageStatusFailed)
	}
}

func TestCycleCompletesCookAndMarksDone(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	rt := newMockRuntime()
	wt := &fakeWorktree{}
	ar := &fakeTracker{}
	briefWithPlans := mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "test", State: tracker.IssueTodo}}}
	cfg := config.DefaultConfig()
	cfg.Mode = "auto"
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  ar,
		Mise:     &fakeMise{brief: briefWithPlans},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("spawn cycle: %v", err)
	}
	if len(rt.sessions) != 1 {
		t.Fatalf("sessions = %d", len(rt.sessions))
	}
	rt.sessions[0].complete("completed")
	trackTestOrder(t, l, "42")

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}
	runEffectsUntilIdle(t, l)
	if got := ar.doneCalls(); len(got) != 1 || got[0] != "42" {
		t.Fatalf("backlog done calls = %#v", got)
	}
	// Verify the order was removed from orders.json after completion.
	updatedOrders, err := readOrders(l.deps.OrdersFile)
	if err != nil {
		t.Fatalf("read orders after completion: %v", err)
	}
	for _, order := range updatedOrders.Orders {
		if order.ID == "42" {
			t.Fatal("order 42 should have been removed after completion")
		}
	}
}

func TestCycleCommitFailureForwardsToSchedulerWithoutCrashing(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := writeTestOrders(t, runtimeDir, orders)

	rt := newMockRuntime()
	wt := &fakeWorktree{
		commitErr: errors.New("commit worktree 42: index.lock exists"),
	}
	cfg := config.DefaultConfig()
	cfg.Mode = "auto"
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: wt,
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	ctrl := &mockController{steerable: true}
	l.cooks.activeCooksByOrder[ScheduleTaskKey()] = &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    ScheduleTaskKey(),
			stageIndex: 0,
			stage: Stage{
				TaskKey: ScheduleTaskKey(),
				Skill:   "schedule",
				Status:  StageStatusActive,
			},
		},
		session: &steerableSession{
			mockSession: &mockSession{id: "scheduler-session", status: "running", done: make(chan struct{})},
			ctrl:        ctrl,
		},
	}

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("spawn cycle: %v", err)
	}
	if len(rt.sessions) != 1 {
		t.Fatalf("sessions = %d", len(rt.sessions))
	}
	rt.sessions[0].complete("completed")

	// Commit failure should be handled as a stage failure and forwarded to the
	// scheduler, not returned as a fatal loop cycle error.
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle should not crash on commit failure: %v", err)
	}

	updatedOrders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders after commit failure: %v", err)
	}
	found := false
	for _, order := range updatedOrders.Orders {
		if order.ID == "42" {
			found = true
			if order.Status != OrderStatusFailed {
				t.Fatalf("order status = %q, want %q", order.Status, OrderStatusFailed)
			}
			if got := order.Stages[0].Status; got != StageStatusFailed {
				t.Fatalf("stage status = %q, want %q", got, StageStatusFailed)
			}
		}
	}
	if !found {
		t.Fatal("order 42 should remain in orders.json after commit failure")
	}
	if got := l.canonical.Orders["42"].Stages[0].Status; got == state.StageReview {
		t.Fatal("commit failure should not park the stage for review")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ctrl.mu.Lock()
		sent := ctrl.sendCalls
		ctrl.mu.Unlock()
		if sent > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if ctrl.sendCalls == 0 {
		t.Fatal("expected commit failure message to be forwarded to scheduler")
	}
	if !strings.Contains(ctrl.lastSentMessage, "[stage_failed]") {
		t.Fatalf("scheduler message = %q, want stage_failed tag", ctrl.lastSentMessage)
	}
	if !strings.Contains(ctrl.lastSentMessage, "commit stage: commit worktree 42: index.lock exists") {
		t.Fatalf("scheduler message = %q, want the commit error", ctrl.lastSentMessage)
	}
}

func TestCycleEntersIdleWhenNoPlansRemain(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	rt := newMockRuntime()
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	if l.state != StateIdle {
		t.Fatalf("state = %s, want idle", l.state)
	}
	if len(rt.calls) != 0 {
		t.Fatalf("expected no spawn calls when idle, got %d", len(rt.calls))
	}

	statusPath := filepath.Join(runtimeDir, "status.json")
	status, err := statusfile.Read(statusPath)
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status.LoopState != "idle" {
		t.Fatalf("status loop_state = %q, want idle", status.LoopState)
	}
}

func TestCycleIdleWakesWhenPlansAppear(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	fm := &fakeMise{}
	rt := newMockRuntime()
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     fm,
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})

	// First cycle: no plans → idle
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle 1: %v", err)
	}
	if l.state != StateIdle {
		t.Fatalf("state after cycle 1 = %s, want idle", l.state)
	}

	// Simulate new backlog items appearing
	fm.brief = mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "test", State: tracker.IssueTodo}}}

	// Second cycle: idle → running, bootstraps schedule
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle 2: %v", err)
	}
	if l.state != StateRunning {
		t.Fatalf("state after cycle 2 = %s, want running", l.state)
	}
	if len(rt.calls) != 1 {
		t.Fatalf("expected 1 spawn call after wake, got %d", len(rt.calls))
	}
	if rt.calls[0].Skill != "schedule" {
		t.Fatalf("expected schedule spawn, got skill %q", rt.calls[0].Skill)
	}
}

func TestCycleBootstrapsScheduleUsesRegistrySkill(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	rt := newMockRuntime()
	wt := &fakeWorktree{}
	briefWithPlans := mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "test", State: tracker.IssueTodo}}}
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{brief: briefWithPlans},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	if len(rt.calls) != 1 {
		t.Fatalf("spawn calls = %d", len(rt.calls))
	}
	if rt.calls[0].Skill != "schedule" {
		t.Fatalf("spawn skill = %q", rt.calls[0].Skill)
	}
	expectedMise := filepath.Join(runtimeDir, "mise.json")
	if !strings.Contains(rt.calls[0].Prompt, "Use Skill(schedule) to refresh the schedule from "+expectedMise+".") {
		t.Fatalf("spawn prompt missing skill invocation: %q", rt.calls[0].Prompt)
	}
	expectedOrdersNext := filepath.Join(runtimeDir, "orders-next.json")
	if !strings.Contains(rt.calls[0].Prompt, expectedOrdersNext) {
		t.Fatalf("spawn prompt missing orders-next.json instruction: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(rt.calls[0].Prompt, "orders.json schema (JSON):") {
		t.Fatalf("spawn prompt missing orders schema: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(rt.calls[0].Prompt, "Task types you may schedule:") {
		t.Fatalf("spawn prompt missing task type catalog: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(rt.calls[0].Prompt, "- schedule: ") || !strings.Contains(rt.calls[0].Prompt, "- execute: ") {
		t.Fatalf("spawn prompt missing key+schedule task type guidance: %q", rt.calls[0].Prompt)
	}
	if strings.Contains(rt.calls[0].Prompt, "| config: ") || strings.Contains(rt.calls[0].Prompt, "| synthetic: ") {
		t.Fatalf("spawn prompt should not include verbose task type metadata: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(rt.calls[0].Prompt, "Do not modify "+expectedMise+".") {
		t.Fatalf("spawn prompt missing mise immutability note: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(rt.calls[0].Prompt, "Only ask the user a question when backlog is empty and no actionable work exists") {
		t.Fatalf("spawn prompt missing empty-backlog question guidance: %q", rt.calls[0].Prompt)
	}
	if !strings.Contains(
		rt.calls[0].Prompt,
		"You may synthesize orders for task types that don't require backlog items",
	) {
		t.Fatalf("spawn prompt missing synthesized-order guidance: %q", rt.calls[0].Prompt)
	}
	if strings.Contains(rt.calls[0].Prompt, "mise.json schema (JSON):") {
		t.Fatalf("spawn prompt must not include mise schema: %q", rt.calls[0].Prompt)
	}
	if !rt.calls[0].AllowPrimaryCheckout {
		t.Fatal("expected schedule spawn to allow primary checkout")
	}
	if rt.calls[0].WorktreePath != projectDir {
		t.Fatalf("worktree path = %q, want %q", rt.calls[0].WorktreePath, projectDir)
	}
	if len(wt.created) != 0 {
		t.Fatalf("unexpected worktree creates: %#v", wt.created)
	}

	// Verify the schedule order was bootstrapped into orders.json.
	updatedOrders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(updatedOrders.Orders) != 1 || updatedOrders.Orders[0].ID != ScheduleTaskKey() {
		t.Fatalf("expected schedule bootstrap order, got %#v", updatedOrders.Orders)
	}
	if len(updatedOrders.Orders[0].Stages) < 1 || updatedOrders.Orders[0].Stages[0].Skill != "schedule" {
		t.Fatalf("schedule order skill mismatch: %#v", updatedOrders.Orders[0].Stages)
	}
}

func TestProcessControlCommandsPauseAndAck(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	control := filepath.Join(runtimeDir, "control.ndjson")
	if err := os.WriteFile(control, []byte(`{"id":"cmd-1","action":"pause"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write control: %v", err)
	}

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      func() time.Time { return time.Date(2026, 2, 22, 23, 0, 0, 0, time.UTC) },
	})
	if err := l.processControlCommands(); err != nil {
		t.Fatalf("process commands: %v", err)
	}
	if l.state != StatePaused {
		t.Fatalf("state = %s", l.state)
	}

	ackPath := filepath.Join(runtimeDir, "control-ack.ndjson")
	data, err := os.ReadFile(ackPath)
	if err != nil {
		t.Fatalf("read ack file: %v", err)
	}
	var ack ControlAck
	if err := json.Unmarshal(data[:len(data)-1], &ack); err != nil {
		t.Fatalf("parse ack: %v", err)
	}
	if ack.ID != "cmd-1" || ack.Status != "ok" {
		t.Fatalf("ack = %#v", ack)
	}
	if ack.Failure != nil {
		t.Fatalf("ack failure = %#v, want nil", ack.Failure)
	}
}

func TestProcessControlCommandsInvalidJSONWritesTypedFailureAck(t *testing.T) {
	ack := processSingleControlCommand(t, `{"id":"cmd-1","action":"pause"`)
	if ack.Status != "error" {
		t.Fatalf("status = %q, want error", ack.Status)
	}
	if ack.Message != "invalid command JSON" {
		t.Fatalf("message = %q, want invalid command JSON", ack.Message)
	}
	if ack.Failure == nil {
		t.Fatal("failure metadata missing from invalid-json ack")
	}
	if ack.Failure.Class != failure.FailureClassBackendRecoverable {
		t.Fatalf("failure class = %q, want %q", ack.Failure.Class, failure.FailureClassBackendRecoverable)
	}
	if ack.Failure.Recoverability != failure.FailureRecoverabilityRecoverable {
		t.Fatalf("recoverability = %q, want %q", ack.Failure.Recoverability, failure.FailureRecoverabilityRecoverable)
	}
	if ack.Failure.Owner != failure.FailureOwnerBackend {
		t.Fatalf("owner = %q, want %q", ack.Failure.Owner, failure.FailureOwnerBackend)
	}
	if ack.Failure.Scope != failure.FailureScopeSystem {
		t.Fatalf("scope = %q, want %q", ack.Failure.Scope, failure.FailureScopeSystem)
	}
}

func TestProcessControlCommandsMissingStopTargetUsesFailureStateMessage(t *testing.T) {
	ack := processSingleControlCommand(t, `{"id":"cmd-1","action":"stop"}`)
	if ack.Status != "error" {
		t.Fatalf("status = %q, want error", ack.Status)
	}
	if ack.Message != "stop target missing" {
		t.Fatalf("message = %q, want %q", ack.Message, "stop target missing")
	}
	assertFailureStateMessage(t, ack.Message)
	if ack.Failure == nil {
		t.Fatal("failure metadata missing from stop ack")
	}
	if ack.Failure.Class != failure.FailureClassBackendRecoverable {
		t.Fatalf("failure class = %q, want %q", ack.Failure.Class, failure.FailureClassBackendRecoverable)
	}
	if ack.Failure.Recoverability != failure.FailureRecoverabilityRecoverable {
		t.Fatalf("recoverability = %q, want %q", ack.Failure.Recoverability, failure.FailureRecoverabilityRecoverable)
	}
	if ack.Failure.Owner != failure.FailureOwnerBackend {
		t.Fatalf("owner = %q, want %q", ack.Failure.Owner, failure.FailureOwnerBackend)
	}
	if ack.Failure.Scope != failure.FailureScopeSystem {
		t.Fatalf("scope = %q, want %q", ack.Failure.Scope, failure.FailureScopeSystem)
	}
}

func TestRemoveOrderMissingIDUsesFailureStateMessage(t *testing.T) {
	projectDir := t.TempDir()
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})

	err := l.removeOrder("", "test")
	if err == nil {
		t.Fatal("expected removeOrder to fail for empty ID")
	}
	if err.Error() != "remove order ID missing" {
		t.Fatalf("message = %q, want %q", err.Error(), "remove order ID missing")
	}
	assertFailureStateMessage(t, err.Error())
}

func TestRemoveOrderDeletesCanonicalOrder(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	orders := OrdersFile{
		Orders: []Order{
			scheduleOrder(config.DefaultConfig(), ""),
			testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"),
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})
	l.canonical = state.State{
		Orders: map[string]state.OrderNode{
			scheduleOrderID: {OrderID: scheduleOrderID, Status: state.OrderActive},
			"42":            {OrderID: "42", Status: state.OrderActive},
		},
		Mode: state.RunModeAuto,
	}
	l.canonicalLoaded = true

	if err := l.removeOrder(scheduleOrderID, "test"); err != nil {
		t.Fatalf("removeOrder: %v", err)
	}
	if _, ok := l.canonical.Orders[scheduleOrderID]; ok {
		t.Fatal("expected canonical schedule order to be removed")
	}
	if _, ok := l.canonical.Orders["42"]; !ok {
		t.Fatal("expected non-removed canonical order to remain")
	}
	current, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(current.Orders) != 1 || current.Orders[0].ID != "42" {
		t.Fatalf("orders after remove = %#v, want only order 42", current.Orders)
	}
}

func TestSteerScheduleRegeneratesOrdersWithPromptRationale(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise: &fakeMise{brief: mise.Brief{
			Backlog: []tracker.Issue{{Key: "1", Title: "Fix", State: tracker.IssueTodo}},
		}},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: ordersPath,
	})

	if err := l.steer(ScheduleTaskKey(), "schedule security tasks"); err != nil {
		t.Fatalf("steer schedule: %v", err)
	}
	orders, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(orders.Orders) != 1 {
		t.Fatalf("orders count = %d", len(orders.Orders))
	}
	if orders.Orders[0].ID != ScheduleTaskKey() {
		t.Fatalf("unexpected id: %q", orders.Orders[0].ID)
	}
	if orders.Orders[0].Title == "Fix" {
		t.Fatalf("expected schedule order, got backlog item title %q", orders.Orders[0].Title)
	}
	if orders.Orders[0].Rationale != "Chef steer: schedule security tasks" {
		t.Fatalf("unexpected rationale: %q", orders.Orders[0].Rationale)
	}
}

func TestOrderWorktreeName(t *testing.T) {
	if name := orderWorktreeName("plan-42"); name != "plan-42" {
		t.Fatalf("orderWorktreeName(plan-42) = %q, want it unchanged", name)
	}
	name := orderWorktreeName("Plan 49/Phase:10")
	if !strings.HasPrefix(name, "plan-49-phase-10-") || len(name) != len("plan-49-phase-10-")+8 {
		t.Fatalf("orderWorktreeName = %q, want plan-49-phase-10 and an 8-character hash", name)
	}
	long := strings.Repeat("a", 50)
	one, two := orderWorktreeName(long+"-one"), orderWorktreeName(long+"-two")
	if one == two || len(one) > 48 || len(two) > 48 {
		t.Fatalf("long IDs map to %q and %q, want distinct names of at most 48 characters", one, two)
	}
}

func TestOrderBranchName(t *testing.T) {
	tests := []struct {
		name       string
		orderID    string
		trackerKey string
		title      string
		want       string
	}{
		{"no tracker", "42", "", "Fix the login page", "polaris/42-fix-the-login-page"},
		{"tracker key", "42", "ENG-123", "Fix login", "eng-123-fix-login"},
		{"collapses dashes", "Plan 49/Phase:10", "", "a -- b", "polaris/plan-49-phase-10-a-b"},
		{"empty title", "42", "", "", "polaris/42"},
		{"long title", "42", "", strings.Repeat("word ", 30), "polaris/42-word-word-word-word-word-word-word-word-word"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := orderBranchName(tc.orderID, tc.trackerKey, tc.title)
			if got != tc.want {
				t.Fatalf("orderBranchName = %q, want %q", got, tc.want)
			}
			if len(got) > orderBranchMaxLen {
				t.Fatalf("branch %q is %d characters, max %d", got, len(got), orderBranchMaxLen)
			}
			for _, r := range got {
				if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '/' {
					t.Fatalf("branch %q has character %q", got, r)
				}
			}
		})
	}
}

func TestCycleRegistryErrorBlocksAfterThreeFailures(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	// Create a loop with a registry error (simulates discovery failure)
	l := &Loop{
		projectDir:  projectDir,
		runtimeDir:  runtimeDir,
		registryErr: errors.New("task type discovery failed: bad frontmatter"),
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{},
			adoptedTargets:     map[string]string{},
		},
		cmds: cmdProcessor{
			processedIDs: map[string]struct{}{},
		},
		deps: Dependencies{
			Mise:       &fakeMise{brief: mise.Brief{}},
			Monitor:    fakeMonitor{},
			Now:        time.Now,
			StatusFile: filepath.Join(runtimeDir, "status.json"),
		},
	}

	// First two cycles skip with no error (resilient path).
	for i := 0; i < 2; i++ {
		err := l.Cycle(context.Background())
		if err != nil {
			t.Fatalf("cycle %d: expected no error, got: %v", i+1, err)
		}
	}

	// Third cycle returns the fatal registry error.
	err := l.Cycle(context.Background())
	if err == nil {
		t.Fatal("expected Cycle to return registry error after 3 failures")
	}
	if !strings.Contains(err.Error(), "task type discovery failed") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestReadSessionTargetAcceptsRichIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt.txt")
	content := "[order:plan/phase_02-ticket.7]\n\nContext: test"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	target := loopruntime.ReadSessionTarget(path)
	if target != "plan/phase_02-ticket.7" {
		t.Fatalf("target = %q", target)
	}
}

func TestReadSessionTargetDetectsSchedulePrompt(t *testing.T) {
	for _, content := range []string{
		"Use Skill(schedule) to refresh the queue from .polaris/state/mise.json.",
		"Use Skill(schedule) to refresh the schedule from /tmp/proj/.polaris/state/mise.json.",
		buildSchedulePrompt("schedule", "", Order{ID: "schedule"}, "", paths.New("/tmp/proj").State, "", nil, nil),
	} {
		path := filepath.Join(t.TempDir(), "prompt.txt")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write prompt: %v", err)
		}
		target := loopruntime.ReadSessionTarget(path)
		if target != ScheduleTaskKey() {
			t.Fatalf("target = %q for prompt %q", target, content)
		}
	}
}

func TestCycleRemovesStaleAdoptedSlotsBeforeScheduling(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions", "stale-session"), 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", "stale-session", "meta.json"),
		[]byte(`{"status":"exited"}`),
		0o644,
	); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Concurrency.MaxConcurrency = 1
	rt := newMockRuntime()
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": rt},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	l.cooks.adoptedTargets = map[string]string{"legacy-1": "stale-session"}

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(rt.calls) != 1 {
		t.Fatalf("spawn calls = %d", len(rt.calls))
	}
	if len(l.cooks.adoptedTargets) != 0 {
		t.Fatalf("expected stale adopted target to be removed, got %#v", l.cooks.adoptedTargets)
	}
}

func TestCycleStampsLoopStateWhenPaused(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Mode = "supervised"
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	l.state = StatePaused

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	statusPath := filepath.Join(runtimeDir, "status.json")
	status, err := statusfile.Read(statusPath)
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status.Mode != "supervised" {
		t.Fatalf("mode = %q, want supervised", status.Mode)
	}
}

func TestCycleStampsLoopStateWhenDraining(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Mode = "auto"
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	l.state = StateDraining

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}

	statusPath := filepath.Join(runtimeDir, "status.json")
	status, err := statusfile.Read(statusPath)
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status.Mode != "auto" {
		t.Fatalf("mode = %q, want auto", status.Mode)
	}
}

func TestCycleCompletesAdoptedCookFromMetaState(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	sessionID := "adopted-session"
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions", sessionID), 0o755); err != nil {
		t.Fatalf("mkdir session: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", sessionID, "meta.json"),
		[]byte(`{"status":"completed"}`),
		0o644,
	); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", sessionID, "prompt.txt"),
		[]byte("Work backlog item 42\n"),
		0o644,
	); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	worktreePath := filepath.Join(projectDir, ".worktrees", "42")
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", sessionID, "spawn.json"),
		[]byte(`{"worktree_path":"`+worktreePath+`"}`),
		0o644,
	); err != nil {
		t.Fatalf("write spawn metadata: %v", err)
	}
	orders := OrdersFile{Orders: []Order{testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")}}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	briefWithPlans := mise.Brief{Backlog: []tracker.Issue{{Key: "42", Title: "test", State: tracker.IssueTodo}}}
	wt := &fakeWorktree{}
	ar := &fakeTracker{}
	cfg := config.DefaultConfig()
	cfg.Mode = "auto"
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: wt,
		Tracker:  ar,
		Mise:     &fakeMise{brief: briefWithPlans},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
		Now:      time.Now,
	})
	l.cooks.adoptedTargets = map[string]string{"42": sessionID}
	l.cooks.adoptedSessions = []string{sessionID}
	trackTestOrder(t, l, "42")

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	runEffectsUntilIdle(t, l)
	if got := ar.doneCalls(); len(got) != 1 || got[0] != "42" {
		t.Fatalf("unexpected done calls: %#v", got)
	}
	if len(l.cooks.adoptedTargets) != 0 {
		t.Fatalf("expected adopted targets to be cleared, got %#v", l.cooks.adoptedTargets)
	}
	// Verify the order was removed from orders.json after completion.
	updatedOrders, err := readOrders(l.deps.OrdersFile)
	if err != nil {
		t.Fatalf("read orders after adopted completion: %v", err)
	}
	for _, order := range updatedOrders.Orders {
		if order.ID == "42" {
			t.Fatal("order 42 should have been removed after completion")
		}
	}
}
