package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/simulator"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/worktree"
)

// The order every cleanup test builds: ALE-1 on its branch, with a tester
// and a student on sub-branches and a teacher on the order branch.
const (
	cleanupOrderID     = "ALE-1"
	cleanupOrderBranch = "ale-1-reader"
	// A clone recorded in the loop record that simctl no longer lists.
	cleanupGoneUDID = "6E2A660D-BA74-486D-9A24-37118FBA8B7D"
)

type cleanupEnv struct {
	loop *Loop
	wt   *fakeWorktree
	sims *fakeSims
	gh   *fakeGitHub
}

func newCleanupEnv(t *testing.T) cleanupEnv {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wt := &fakeWorktree{root: projectDir, branches: map[string]bool{}, worktreeBranch: map[string]string{}}
	sims := &fakeSims{devices: []simulator.Device{
		{Name: "Golden", UDID: "GOLDEN"},
		{Name: "manual-mihon", UDID: "MANUAL"},
	}}
	gh := newFakeGitHub()
	l := New(projectDir, "polaris", iosConfig(2), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		GitHub:     gh,
		Simulators: sims,
	})
	l.canonicalLoaded = true
	return cleanupEnv{loop: l, wt: wt, sims: sims, gh: gh}
}

// orderWorktree is the order's own worktree name; agent names one of its
// agents'.
func (e cleanupEnv) orderWorktree() string { return orderWorktreeName(cleanupOrderID) }
func (e cleanupEnv) agentWorktree(agentID string) string {
	return e.orderWorktree() + "--" + agentID
}
func (e cleanupEnv) cloneName(holder string) string {
	return state.SimCloneName(state.SimProjectTag(e.loop.projectDir), cleanupOrderID, holder)
}
func (e cleanupEnv) state(rel string) string {
	return filepath.Join(e.loop.runtimeDir, filepath.FromSlash(rel))
}

// addOrder puts ALE-1 in canonical state with status and PR, and lays out
// what it left: worktrees, branches, simulators and files.
func (e cleanupEnv) addOrder(t *testing.T, status state.OrderLifecycleStatus, pr int) {
	t.Helper()
	started := time.Now().Add(-time.Hour)
	agent := func(id, branch, worktreeName string) state.AgentNode {
		return state.AgentNode{ID: id, Role: strings.TrimRight(id, "-0123456789"), Status: state.AgentDone, Branch: branch, Worktree: worktreeName, StartedAt: started}
	}
	order := state.OrderNode{
		OrderID: cleanupOrderID,
		Status:  status,
		Stages: []state.StageNode{{TaskKey: "drive", Status: state.StageCompleted, Attempts: []state.AttemptNode{{
			AttemptID: "a0", Status: state.AttemptCompleted, StartedAt: started, CompletedAt: started.Add(time.Minute),
		}}}},
		Delivery: &state.OrderDeliveryNode{Branch: cleanupOrderBranch, PRNumber: pr},
		Agents: []state.AgentNode{
			agent("teacher-1", cleanupOrderBranch, e.orderWorktree()),
			agent("tester-2", cleanupOrderBranch+"--tester-2", e.agentWorktree("tester-2")),
			agent("student-1", cleanupOrderBranch+"--student-1", e.agentWorktree("student-1")),
		},
	}
	if status == state.OrderActive {
		order.Stages[0].Status = state.StageRunning
	}
	e.loop.canonical.Orders = map[string]state.OrderNode{cleanupOrderID: order}

	for _, name := range []string{e.orderWorktree(), e.agentWorktree("tester-2"), e.agentWorktree("student-1")} {
		if err := os.MkdirAll(worktree.WorktreePath(e.loop.projectDir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, branch := range []string{cleanupOrderBranch, cleanupOrderBranch + "--tester-2", cleanupOrderBranch + "--student-1", "ale-12-other"} {
		e.wt.branches[branch] = true
	}
	e.sims.devices = append(e.sims.devices,
		simulator.Device{Name: e.cloneName("tester-2"), UDID: "TESTER-CLONE"},
		simulator.Device{Name: state.SimCloneName(state.SimProjectTag(e.loop.projectDir), "ALE-12", "tester-2"), UDID: "OTHER-ORDER"},
		simulator.Device{Name: state.SimCloneName("ffff0000", cleanupOrderID, "tester-2"), UDID: "OTHER-PROJECT"},
	)
	cloned, err := json.Marshal(agentwatch.LoopRecord{At: started, Kind: agentwatch.LoopRecordSimCloned, Attrs: map[string]string{
		"holder": "student-1", "name": e.cloneName("student-1"), "udid": cleanupGoneUDID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"orders/ALE-1/log.md":                               "- started\n",
		"orders/ALE-1/enforce.ndjson":                       "{}\n",
		"orders/ALE-1/loop.ndjson":                          string(cloned) + "\n",
		"orders/ALE-1/verify.sh":                            "#!/bin/sh\n",
		"orders/ALE-1/plan.md":                              "plan\n",
		"orders/ALE-1/agents/tester-2/brief.md":             "brief\n",
		"orders/ALE-1/agents/tester-2/report.md":            "report\n",
		"orders/ALE-1/agents/tester-2/scratch/jobs/j1/out":  "log\n",
		"orders/ALE-1/agents/teacher-1/instructions.md":     "do it\n",
		"orders/ALE-1/agents/teacher-1/review.md":           "notes\n",
		"orders/ALE-1/agents/teacher-1/DerivedData/Build/x": "obj\n",
		"orders/ALE-1/agents/student-1/scratch/dd/Build/x":  "obj\n",
		"orders/ALE-1/stages/0/scratch/notes":               "x\n",
		"sessions/ALE-1-abc/raw.ndjson":                     "{}\n",
		"proof/ALE-1/manifest.json":                         "{}\n",
		"proof/ALE-1/p-1.png":                               "png",
		"proof/ALE-1/derived/cache.json":                    "{}\n",
		"derived/ALE-1/tester-2/Build/x":                    "obj\n",
		"profile/ALE-1/profiler-1/raw/p95.json":             "{}\n",
		"pilot/ALE-1/pilot-1/lease":                         "sim\n",
		"test-proof/ALE-1/tests.json":                       "{}\n",
		"orders/ALE-12/agents/tester-2/scratch/keep":        "other order\n",
		"derived/ALE-12/tester-2/x":                         "other order\n",
	}
	for rel, content := range files {
		path := e.state(rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// keptFiles are the files a cleanup must leave.
var keptFiles = []string{
	"orders/ALE-1/log.md", "orders/ALE-1/enforce.ndjson", "orders/ALE-1/loop.ndjson", "orders/ALE-1/verify.sh",
	"orders/ALE-1/plan.md", "orders/ALE-1/agents/tester-2/brief.md", "orders/ALE-1/agents/tester-2/report.md",
	"orders/ALE-1/agents/teacher-1/instructions.md", "orders/ALE-1/agents/teacher-1/review.md",
	"sessions/ALE-1-abc/raw.ndjson", "proof/ALE-1/manifest.json", "proof/ALE-1/p-1.png",
	"orders/ALE-12/agents/tester-2/scratch/keep", "derived/ALE-12/tester-2/x",
}

// removedFiles are the order's working files a cleanup removes.
var removedFiles = []string{
	"orders/ALE-1/agents/tester-2/scratch", "orders/ALE-1/agents/student-1/scratch",
	"orders/ALE-1/agents/teacher-1/DerivedData", "orders/ALE-1/stages/0/scratch",
	"derived/ALE-1", "profile/ALE-1", "pilot/ALE-1", "test-proof/ALE-1", "proof/ALE-1/derived",
}

func (e cleanupEnv) cleanUp(t *testing.T) {
	t.Helper()
	e.loop.cleanUpDoneOrders(context.Background())
}

func (e cleanupEnv) assertFiles(t *testing.T, kept, removed []string) {
	t.Helper()
	for _, rel := range kept {
		if _, err := os.Stat(e.state(rel)); err != nil {
			t.Errorf("%s was removed: %v", rel, err)
		}
	}
	for _, rel := range removed {
		if _, err := os.Stat(e.state(rel)); !os.IsNotExist(err) {
			t.Errorf("%s was left behind (%v)", rel, err)
		}
	}
}

func (e cleanupEnv) worktreeExists(name string) bool {
	_, err := os.Stat(worktree.WorktreePath(e.loop.projectDir, name))
	return err == nil
}

func (e cleanupEnv) simNames() []string {
	names := e.sims.names()
	sort.Strings(names)
	return names
}

// TestCleanupOfAMergedOrderRemovesEverythingItLeft cleans up an order
// whose PR merged: its worktrees, every local branch, the remote branch,
// its clones (listed, or only recorded with a data folder left) and its
// working files go. Its records, proof and sessions stay, and so does
// everything of other orders and every simulator that is not its clone.
func TestCleanupOfAMergedOrderRemovesEverythingItLeft(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.gh.prs[7] = &github.PRState{Number: 7, State: github.PRStatusMerged, HeadRef: cleanupOrderBranch}
	env.gh.branches[cleanupOrderBranch] = "sha"
	env.cleanUp(t)

	for _, name := range []string{env.orderWorktree(), env.agentWorktree("tester-2"), env.agentWorktree("student-1")} {
		if env.worktreeExists(name) {
			t.Errorf("worktree %s left behind", name)
		}
	}
	for _, branch := range []string{cleanupOrderBranch, cleanupOrderBranch + "--tester-2", cleanupOrderBranch + "--student-1"} {
		if env.wt.branches[branch] {
			t.Errorf("branch %s left behind", branch)
		}
	}
	if !env.wt.branches["ale-12-other"] {
		t.Error("another order's branch was deleted")
	}
	if _, ok := env.gh.branches[cleanupOrderBranch]; ok {
		t.Error("remote branch left behind")
	}
	want := []string{"Golden", "manual-mihon", state.SimCloneName("ffff0000", cleanupOrderID, "tester-2"),
		state.SimCloneName(state.SimProjectTag(env.loop.projectDir), "ALE-12", "tester-2")}
	sort.Strings(want)
	if got := env.simNames(); !reflect.DeepEqual(got, want) {
		t.Errorf("simulators = %v, want %v", got, want)
	}
	if got := env.sims.deleted; !reflect.DeepEqual(got, []string{cleanupGoneUDID, "TESTER-CLONE"}) {
		t.Errorf("deleted simulators %v, want the recorded clone and the listed one only", got)
	}
	env.assertFiles(t, keptFiles, removedFiles)

	logText, err := os.ReadFile(env.state("orders/ALE-1/log.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logText), "polaris: cleaned up the done order: removed worktree "+env.orderWorktree()) {
		t.Errorf("order log has no cleanup line:\n%s", logText)
	}
	record, err := os.ReadFile(env.state("orders/ALE-1/loop.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"kind":"cleaned-up"`) {
		t.Errorf("loop record has no cleanup:\n%s", record)
	}
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Error("cleanup not settled")
	}
}

// TestCleanupOfAHeldOrderKeepsItsBranch cleans up an order marked done
// with no PR ever raised: its branch is the only copy of its work, so it
// stays, with every sub-branch that has commits on neither it nor main.
func TestCleanupOfAHeldOrderKeepsItsBranch(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 0)
	env.wt.landed = map[string]bool{cleanupOrderBranch + "--tester-2": true}
	env.cleanUp(t)

	if !env.wt.branches[cleanupOrderBranch] {
		t.Error("the order branch of a held order was deleted")
	}
	if env.wt.branches[cleanupOrderBranch+"--tester-2"] {
		t.Error("a sub-branch whose commits all landed was kept")
	}
	if !env.wt.branches[cleanupOrderBranch+"--student-1"] {
		t.Error("a sub-branch with commits nowhere else was deleted")
	}
	if env.worktreeExists(env.orderWorktree()) {
		t.Error("the clean order worktree was kept")
	}
	if calls := env.gh.Calls(); len(calls) != 0 {
		t.Errorf("GitHub called for a held order: %v", calls)
	}
	env.assertFiles(t, keptFiles, removedFiles)
}

// TestCleanupKeepsAHeldOrdersUncommittedWork keeps a worktree with
// uncommitted changes, and its branch, when no PR holds the work.
func TestCleanupKeepsAHeldOrdersUncommittedWork(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 0)
	env.wt.landed = map[string]bool{cleanupOrderBranch + "--student-1": true}
	env.wt.dirty = map[string]bool{env.agentWorktree("student-1"): true}
	env.cleanUp(t)

	if !env.worktreeExists(env.agentWorktree("student-1")) || !env.wt.branches[cleanupOrderBranch+"--student-1"] {
		t.Error("a worktree with uncommitted changes, or its branch, was removed")
	}
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Error("keeping work counted as a failure")
	}
}

// TestCleanupLeavesARunningOrderAlone touches nothing of an order that is
// not done, nor of a failed one, which can be requeued.
func TestCleanupLeavesARunningOrderAlone(t *testing.T) {
	for _, status := range []state.OrderLifecycleStatus{state.OrderActive, state.OrderInReview, state.OrderFailed} {
		t.Run(string(status), func(t *testing.T) {
			env := newCleanupEnv(t)
			env.addOrder(t, status, 7)
			env.cleanUp(t)
			if len(env.wt.cleaned) != 0 || len(env.wt.deletedBranches) != 0 || len(env.sims.deleted) != 0 || len(env.gh.Calls()) != 0 {
				t.Fatalf("cleaned %v, deleted branches %v, simulators %v, GitHub %v",
					env.wt.cleaned, env.wt.deletedBranches, env.sims.deleted, env.gh.Calls())
			}
			env.assertFiles(t, append(slices.Clone(keptFiles), removedFiles...), nil)
		})
	}
}

// TestCleanupWaitsForTheOrdersSessions does not clean an order while an
// agent session of it is still stopping.
func TestCleanupWaitsForTheOrdersSessions(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.loop.agents.retiring["s1"] = &retiringSession{worktree: env.agentWorktree("tester-2")}
	env.cleanUp(t)
	if len(env.wt.cleaned) != 0 || env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatalf("cleaned %v while a session was stopping", env.wt.cleaned)
	}
	delete(env.loop.agents.retiring, "s1")
	env.cleanUp(t)
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("not cleaned once the session ended")
	}
}

// TestSecondCleanupDoesNothing finds the cleanup record of a cleaned
// order, in this loop and in the next, and does nothing again.
func TestSecondCleanupDoesNothing(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.cleanUp(t)
	logBefore, err := os.ReadFile(env.state("orders/ALE-1/log.md"))
	if err != nil {
		t.Fatal(err)
	}
	cleaned, branches, sims, calls := len(env.wt.cleaned), len(env.wt.deletedBranches), env.sims.deleteCalls(), len(env.gh.Calls())

	env.cleanUp(t)
	// A new loop starts with nothing settled and reads the record.
	env.loop.cleanups.settled = map[string]bool{}
	env.cleanUp(t)

	if len(env.wt.cleaned) != cleaned || len(env.wt.deletedBranches) != branches || env.sims.deleteCalls() != sims || len(env.gh.Calls()) != calls {
		t.Fatal("a second cleanup removed something again")
	}
	logAfter, err := os.ReadFile(env.state("orders/ALE-1/log.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(logAfter) != string(logBefore) {
		t.Fatalf("a second cleanup wrote to the order log:\n%s", logAfter)
	}
}

// TestCleanupRunsAgainAfterAFailedStep tries an order again once a step
// failed, and the failure does not stop the other steps.
func TestCleanupRunsAgainAfterAFailedStep(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.gh.errs["PRForBranch"] = os.ErrDeadlineExceeded
	env.cleanUp(t)
	if env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("a failed cleanup settled")
	}
	env.assertFiles(t, keptFiles, removedFiles)
	if _, err := os.Stat(env.state("orders/ALE-1/" + orderCleanupFile)); !os.IsNotExist(err) {
		t.Fatalf("a failed cleanup wrote its record: %v", err)
	}

	delete(env.gh.errs, "PRForBranch")
	env.loop.cleanups.retryAt[cleanupOrderID] = time.Now().Add(-time.Second)
	env.cleanUp(t)
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("the retry did not settle the cleanup")
	}
}

// TestCleanupKeepsARemoteBranchAnotherOpenPRUses leaves the remote branch
// of a merged order when another open PR has it as its head.
func TestCleanupKeepsARemoteBranchAnotherOpenPRUses(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.gh.prs[7] = &github.PRState{Number: 7, State: github.PRStatusMerged, HeadRef: cleanupOrderBranch}
	env.gh.prs[9] = &github.PRState{Number: 9, State: github.PRStatusOpen, HeadRef: cleanupOrderBranch}
	env.gh.branches[cleanupOrderBranch] = "sha"
	env.cleanUp(t)
	if _, ok := env.gh.branches[cleanupOrderBranch]; !ok {
		t.Fatal("deleted a remote branch an open PR uses")
	}
}

// TestStartupSweepCleansAnAlreadyDoneOrder cleans, while the loop starts,
// an order that went done before: ALE-1's tester sub-branch left behind.
func TestStartupSweepCleansAnAlreadyDoneOrder(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	if err := env.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if env.wt.branches[cleanupOrderBranch+"--tester-2"] {
		t.Fatal("the startup sweep left the tester's branch")
	}
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("the startup sweep did not clean the order")
	}
}

// TestStartupSweepFindsNothingLeft settles an already-done order whose
// branches, worktrees, simulators and files someone else removed: missing
// is nothing to do, not a failure, and nothing is written to its log.
func TestStartupSweepFindsNothingLeft(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.wt.branches = map[string]bool{}
	if err := os.RemoveAll(filepath.Dir(worktree.WorktreePath(env.loop.projectDir, env.orderWorktree()))); err != nil {
		t.Fatal(err)
	}
	env.sims.devices = []simulator.Device{{Name: "Golden", UDID: "GOLDEN"}}
	for _, rel := range removedFiles {
		if err := os.RemoveAll(env.state(rel)); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("an order with nothing left did not settle")
	}
	if len(env.wt.deletedBranches) != 0 || len(env.wt.cleaned) != 0 {
		t.Fatalf("deleted branches %v, cleaned %v", env.wt.deletedBranches, env.wt.cleaned)
	}
	logText, err := os.ReadFile(env.state("orders/ALE-1/log.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logText), "failed") {
		t.Fatalf("order log reports a failure:\n%s", logText)
	}
}

// TestCleanupOffTheLoopGoroutine runs the slow steps in the background, as
// a running loop does, and settles the order at the next pass.
func TestCleanupOffTheLoopGoroutine(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCompleted, 7)
	env.loop.cleanups.async = true
	env.cleanUp(t)
	if !env.loop.cleanups.running[cleanupOrderID] {
		t.Fatal("the cleanup is not running")
	}
	env.loop.waitForOrderCleanups(10 * time.Second)
	env.cleanUp(t)
	if env.loop.cleanups.running[cleanupOrderID] || !env.loop.cleanups.settled[cleanupOrderID] {
		t.Fatal("the finished cleanup did not settle")
	}
	env.assertFiles(t, keptFiles, removedFiles)
}

// TestCleanupOfARequeuedOrderRunsAgain cleans an order again once it ran
// after its last cleanup.
func TestCleanupOfARequeuedOrderRunsAgain(t *testing.T) {
	env := newCleanupEnv(t)
	env.addOrder(t, state.OrderCancelled, 0)
	env.cleanUp(t)
	order := env.loop.canonical.Orders[cleanupOrderID]
	if !env.loop.orderCleanedUp(order) {
		t.Fatal("the cleanup record does not show the order cleaned")
	}
	order.Stages[0].Attempts = append(order.Stages[0].Attempts, state.AttemptNode{AttemptID: "a1", StartedAt: time.Now().Add(time.Minute)})
	if env.loop.orderCleanedUp(order) {
		t.Fatal("an order that ran after its cleanup counts as cleaned")
	}
}

// TestDoneOrderReleasesItsLeasesAndDeletesItsClones ends an order whose
// agent holds a simulator: the lease is released, and the cleanup deletes
// the clone the loop failed to delete, at once, and no other simulator.
func TestDoneOrderReleasesItsLeasesAndDeletesItsClones(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	sims.devices = append(sims.devices, simulator.Device{Name: "manual-mihon", UDID: "MANUAL"})
	env.acquire(t, "a")
	env.cycle(t)
	if lease, _ := env.lease(t, "a"); lease.Status != state.SimHeld {
		t.Fatalf("lease = %+v, want held", lease)
	}
	sims.deleteErr = os.ErrPermission
	if ack := env.control(t, ControlCommand{ID: "skip-42", Action: "skip", OrderID: "42"}); ack.Status != "ok" {
		t.Fatalf("skip: %s", ack.Message)
	}
	env.cycle(t)
	if len(env.loop.canonical.Simulators.Leases) != 0 {
		t.Fatalf("leases = %+v, want the done order's released", env.loop.canonical.Simulators.Leases)
	}
	sims.mu.Lock()
	sims.deleteErr = nil
	sims.mu.Unlock()
	// The stopped sessions end.
	for _, id := range []string{"a", "b"} {
		_, session := env.agentCall(t, id)
		session.complete("terminated")
	}
	env.driveSession(t).complete("terminated")
	for i := 0; i < 5 && !env.loop.cleanups.settled["42"]; i++ {
		env.cycle(t)
	}
	if !env.loop.cleanups.settled["42"] {
		t.Fatal("the done order was not cleaned up")
	}
	if got := sims.names(); !reflect.DeepEqual(got, []string{"Golden", "manual-mihon"}) {
		t.Fatalf("simulators = %v, want the clone deleted and the rest kept", got)
	}
	for _, udid := range sims.deleted {
		if udid != "U1" {
			t.Fatalf("deleted %s, which is not the order's clone", udid)
		}
	}
}
