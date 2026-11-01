package loop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/worktree"
)

// rebaseRepo is a project checkout with a bare origin, an order worktree
// on polaris/o1 with one pushed commit, and a second clone that moves main.
type rebaseRepo struct {
	t       *testing.T
	project string
	other   string
	app     *worktree.App
	effects *deliveryEffects
}

// rebaseGitEnv isolates the test's git runs from the developer's config.
var rebaseGitEnv = []string{
	"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
	"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
}

func (r *rebaseRepo) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), rebaseGitEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *rebaseRepo) write(dir, name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func newRebaseRepo(t *testing.T) *rebaseRepo {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping git-backed rebase test in -short mode")
	}
	root := t.TempDir()
	r := &rebaseRepo{t: t, project: filepath.Join(root, "project"), other: filepath.Join(root, "other")}
	origin := filepath.Join(root, "origin.git")
	r.git(root, "init", "-q", "--bare", "--initial-branch=main", origin)
	r.git(root, "clone", "-q", origin, r.project)
	r.git(r.project, "checkout", "-q", "-B", "main")
	// worktree.App runs git without the test env, so the identity and gc
	// settings live in the repo.
	r.git(r.project, "config", "user.email", "t@example.com")
	r.git(r.project, "config", "user.name", "t")
	r.git(r.project, "config", "gc.auto", "0")
	r.write(r.project, "README.md", "# project\n")
	r.write(r.project, "shared.txt", "base\n")
	r.git(r.project, "add", ".")
	r.git(r.project, "commit", "-q", "-m", "init")
	r.git(r.project, "push", "-q", "origin", "main")
	r.git(root, "clone", "-q", origin, r.other)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", r.project, "worktree", "prune", "--expire", "now").Run()
	})

	r.app = &worktree.App{Root: r.project, Quiet: true, IntegrationBranch: "main"}
	if err := r.app.Create("o1", worktree.CreateOpts{Branch: "polaris/o1"}); err != nil {
		t.Fatalf("create order worktree: %v", err)
	}
	r.write(r.worktree(), "feature.txt", "order work\n")
	if _, err := r.app.CommitAll("o1", "feat: add feature"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	client := &github.Client{Dir: r.project, Env: rebaseGitEnv}
	if err := client.Push(context.Background(), "polaris/o1"); err != nil {
		t.Fatalf("push order branch: %v", err)
	}
	r.effects = &deliveryEffects{github: client, worktree: r.app, base: "main"}
	return r
}

func (r *rebaseRepo) worktree() string { return worktree.WorktreePath(r.project, "o1") }

// moveMain commits name on main in the other clone, pushes it and returns
// the new main head.
func (r *rebaseRepo) moveMain(name, content string) string {
	r.t.Helper()
	r.write(r.other, name, content)
	r.git(r.other, "add", name)
	r.git(r.other, "commit", "-q", "-m", "merged elsewhere")
	r.git(r.other, "push", "-q", "origin", "main")
	return r.git(r.other, "rev-parse", "HEAD")
}

func (r *rebaseRepo) rebase(base string) EffectResult {
	return r.effects.rebaseOrder(context.Background(), deliveryEffect(r.t, reducer.EffectRebaseOrder,
		reducer.RebaseOrderPayload{OrderID: "o1", Branch: "polaris/o1", BaseSHA: base}))
}

func (r *rebaseRepo) remoteBranchHead() string {
	r.t.Helper()
	out := r.git(r.project, "ls-remote", "origin", "refs/heads/polaris/o1")
	return strings.Fields(out)[0]
}

func TestRebaseOrderCleanRebasePushes(t *testing.T) {
	r := newRebaseRepo(t)
	main2 := r.moveMain("other.txt", "from main\n")

	result := r.rebase(main2)
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	done := followUpPayload[reducer.RebaseCompletedPayload](t, result, ingest.EventRebaseCompleted)
	head := r.git(r.worktree(), "rev-parse", "HEAD")
	if done.OrderID != "o1" || done.BaseSHA != main2 || done.HeadSHA != head {
		t.Fatalf("rebase_completed = %+v, want base %s head %s", done, main2, head)
	}
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != main2 {
		t.Fatalf("rebased commit's parent = %s, want main %s", parent, main2)
	}
	if remote := r.remoteBranchHead(); remote != head {
		t.Fatalf("remote branch = %s, want the rebased head %s", remote, head)
	}

	// Running it again (a crash before the result applied) changes nothing.
	again := followUpPayload[reducer.RebaseCompletedPayload](t, r.rebase(main2), ingest.EventRebaseCompleted)
	if again != done {
		t.Fatalf("second rebase = %+v, want %+v", again, done)
	}
}

// TestRebaseOrderLocalKeepsRemote rebases a held order's branch without
// pushing it: the remote branch stays where it was.
func TestRebaseOrderLocalKeepsRemote(t *testing.T) {
	r := newRebaseRepo(t)
	before := r.remoteBranchHead()
	main2 := r.moveMain("other.txt", "from main\n")

	result := r.effects.rebaseOrder(context.Background(), deliveryEffect(r.t, reducer.EffectRebaseOrder,
		reducer.RebaseOrderPayload{OrderID: "o1", Branch: "polaris/o1", BaseSHA: main2, Local: true}))
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != main2 {
		t.Fatalf("rebased commit's parent = %s, want main %s", parent, main2)
	}
	if remote := r.remoteBranchHead(); remote != before {
		t.Fatalf("remote branch = %s, want it left at %s", remote, before)
	}
}

// TestRebaseOrderReportsStaleProof says whether the order's proof is out of
// date at the rebased head: proof stamped at the old head is, once main
// brought code; a change only to markdown leaves it current; an order
// with no proof has none to be stale.
func TestRebaseOrderReportsStaleProof(t *testing.T) {
	// An earlier tests item a later one superseded, stamped at no commit:
	// stale whatever happens, but only the latest item of a kind counts.
	superseded := `{"id":"p0","kind":"tests","title":"Tests","sha":"x","created_at":"2026-11-30T00:00:00Z"},`
	for _, tc := range []struct {
		name, file string
		proof      bool
		earlier    string
		want       bool
		kind       string
	}{
		{"code moved under the proof", "other.txt", true, "", true, "tests"},
		{"only docs moved", "notes.md", true, "", false, "tests"},
		{"only docs moved, a superseded item stale", "notes.md", true, superseded, false, "tests"},
		{"no proof", "other.txt", false, "", false, "tests"},
		// The rule is the kind's: a test file leaves a screenshot current,
		// not the test results.
		{"only a test moved, under a screenshot", "zoom_test.go", true, "", false, "screenshot"},
		{"only a test moved, under tests proof", "zoom_test.go", true, "", true, "tests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRebaseRepo(t)
			r.effects.layout = paths.New(r.project)
			if tc.proof {
				dir, err := r.effects.layout.ProofState("o1")
				if err != nil {
					t.Fatal(err)
				}
				stamped := r.git(r.worktree(), "rev-parse", "HEAD")
				manifest := `{"order_id":"o1","items":[` + tc.earlier + `{"id":"p1","kind":"` + tc.kind + `","title":"Proof","sha":"` + stamped + `","created_at":"2026-12-01T00:00:00Z"}]}`
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				r.write(dir, "manifest.json", manifest)
			}
			main2 := r.moveMain(tc.file, "from main\n")
			done := followUpPayload[reducer.RebaseCompletedPayload](t, r.rebase(main2), ingest.EventRebaseCompleted)
			if done.ProofStale != tc.want {
				t.Fatalf("proof_stale = %v, want %v", done.ProofStale, tc.want)
			}
		})
	}
}

// TestRebaseOrderRemovesAttribution checks that a rebase of a branch whose
// pushed commit still carries attribution (made before the policy) pushes
// one-line messages, with a lease on the attributed head the remote has,
// and reports the rewritten head.
func TestRebaseOrderRemovesAttribution(t *testing.T) {
	r := newRebaseRepo(t)
	r.write(r.worktree(), "more.txt", "more\n")
	r.git(r.worktree(), "add", "more.txt")
	r.git(r.worktree(), "commit", "-q", "-m", "feat: add more", "-m", "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>")
	client := &github.Client{Dir: r.project, Env: rebaseGitEnv}
	if err := client.Push(context.Background(), "polaris/o1"); err != nil {
		t.Fatalf("push: %v", err)
	}
	main2 := r.moveMain("other.txt", "from main\n")

	result := r.rebase(main2)
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q", got)
	}
	done := followUpPayload[reducer.RebaseCompletedPayload](t, result, ingest.EventRebaseCompleted)
	head := r.git(r.worktree(), "rev-parse", "HEAD")
	if done.HeadSHA != head || r.remoteBranchHead() != head {
		t.Fatalf("rebase_completed head %s, remote %s, want the worktree head %s", done.HeadSHA, r.remoteBranchHead(), head)
	}
	if msgs := r.git(r.worktree(), "log", "--format=%B", main2+"..HEAD"); msgs != "feat: add more\n\nfeat: add feature" {
		t.Fatalf("messages = %q, want one line each", msgs)
	}
}

func TestRebaseOrderConflictAborts(t *testing.T) {
	r := newRebaseRepo(t)
	r.write(r.worktree(), "shared.txt", "order edit\n")
	if _, err := r.app.CommitAll("o1", "fix: edit shared"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	before := r.git(r.worktree(), "rev-parse", "HEAD")
	remoteBefore := r.remoteBranchHead()
	main2 := r.moveMain("shared.txt", "main edit\n")

	result := r.rebase(main2)
	if got := mustComplete(t, result); got != deliveryOutcomeConflict {
		t.Fatalf("outcome = %q, want conflict", got)
	}
	conflict := followUpPayload[reducer.RebaseConflictedPayload](t, result, ingest.EventRebaseConflicted)
	if conflict.OrderID != "o1" || conflict.BaseSHA != main2 {
		t.Fatalf("rebase_conflicted = %+v", conflict)
	}
	if got := r.git(r.worktree(), "rev-parse", "HEAD"); got != before {
		t.Fatalf("head after conflict = %s, want unchanged %s", got, before)
	}
	if got := r.git(r.worktree(), "status", "--porcelain"); got != "" {
		t.Fatalf("worktree dirty after aborted rebase: %q", got)
	}
	if got := r.remoteBranchHead(); got != remoteBefore {
		t.Fatalf("remote branch moved on a conflict: %s, want %s", got, remoteBefore)
	}
}

func TestRebaseOrderRecreatesCleanedUpWorktree(t *testing.T) {
	r := newRebaseRepo(t)
	if err := r.app.Cleanup("o1", worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(r.worktree()); !os.IsNotExist(err) {
		t.Fatalf("worktree still present after cleanup: %v", err)
	}
	main2 := r.moveMain("other.txt", "from main\n")

	done := followUpPayload[reducer.RebaseCompletedPayload](t, r.rebase(main2), ingest.EventRebaseCompleted)
	if got := r.git(r.worktree(), "branch", "--show-current"); got != "polaris/o1" {
		t.Fatalf("recreated worktree is on %q", got)
	}
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != main2 {
		t.Fatalf("rebased commit's parent = %s, want main %s", parent, main2)
	}
	if r.remoteBranchHead() != done.HeadSHA {
		t.Fatal("remote branch does not have the rebased head")
	}
}

// TestRebaseOrderLeaseRefusesForeignPush: someone else pushed to the order
// branch, so the remote is not at the planned lease and the push is
// refused rather than overwriting their commit.
func TestRebaseOrderLeaseRefusesForeignPush(t *testing.T) {
	r := newRebaseRepo(t)
	planned := r.git(r.worktree(), "rev-parse", "HEAD")
	r.git(r.other, "fetch", "-q", "origin", "polaris/o1")
	r.git(r.other, "checkout", "-q", "-b", "polaris/o1", "FETCH_HEAD")
	r.git(r.other, "commit", "-q", "--allow-empty", "-m", "outside change")
	r.git(r.other, "push", "-q", "origin", "polaris/o1")
	foreign := r.git(r.other, "rev-parse", "HEAD")
	r.git(r.other, "checkout", "-q", "main")
	main2 := r.moveMain("other.txt", "from main\n")

	result := r.effects.rebaseOrder(context.Background(), deliveryEffect(t, reducer.EffectRebaseOrder,
		reducer.RebaseOrderPayload{OrderID: "o1", Branch: "polaris/o1", BaseSHA: main2, LeaseSHA: planned}))
	if result.Status != reducer.EffectResultFailed || result.FollowUp != nil {
		t.Fatalf("result = %+v, want a failed push", result)
	}
	if got := r.remoteBranchHead(); got != foreign {
		t.Fatalf("remote branch = %s, want the foreign commit %s kept", got, foreign)
	}
}

// TestRebaseOrderAfterLostResultPushes reproduces a crash: rebase #1 pushed
// R1, then the loop died before rebase_completed applied, so the restore
// re-plan still leases on the recorded head H0. The worktree at R1 rebases
// to R2 and the remote at R1, our own commit, is leased there.
func TestRebaseOrderAfterLostResultPushes(t *testing.T) {
	r := newRebaseRepo(t)
	h0 := r.git(r.worktree(), "rev-parse", "HEAD")
	rebase := func(base string) EffectResult {
		return r.effects.rebaseOrder(context.Background(), deliveryEffect(t, reducer.EffectRebaseOrder,
			reducer.RebaseOrderPayload{OrderID: "o1", Branch: "polaris/o1", BaseSHA: base, LeaseSHA: h0}))
	}

	main2 := r.moveMain("other.txt", "from main\n")
	first := followUpPayload[reducer.RebaseCompletedPayload](t, rebase(main2), ingest.EventRebaseCompleted)
	if r.remoteBranchHead() != first.HeadSHA {
		t.Fatal("rebase #1 did not push R1")
	}
	// The result is lost; main moves again and the re-plan leases on H0.
	main3 := r.moveMain("third.txt", "more main\n")
	second := followUpPayload[reducer.RebaseCompletedPayload](t, rebase(main3), ingest.EventRebaseCompleted)
	if second.HeadSHA == first.HeadSHA || r.remoteBranchHead() != second.HeadSHA {
		t.Fatalf("remote = %s, want R2 %s (R1 was %s)", r.remoteBranchHead(), second.HeadSHA, first.HeadSHA)
	}
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != main3 {
		t.Fatalf("parent = %s, want %s", parent, main3)
	}
}

// TestRebaseOrderRecoversFromInterruptedRebase: a rebase left half-done is
// aborted and redone, not reported as a conflict.
func TestRebaseOrderRecoversFromInterruptedRebase(t *testing.T) {
	r := newRebaseRepo(t)
	main2 := r.moveMain("other.txt", "from main\n")
	r.git(r.project, "fetch", "-q", "origin", "main")
	stop := exec.Command("git", "rebase", "--exec", "false", main2)
	stop.Dir = r.worktree()
	stop.Env = append(os.Environ(), rebaseGitEnv...)
	if out, err := stop.CombinedOutput(); err == nil {
		t.Fatalf("rebase with a failing exec succeeded:\n%s", out)
	}

	result := r.rebase(main2)
	if got := mustComplete(t, result); got != deliveryOutcomeApplied {
		t.Fatalf("outcome = %q, want applied", got)
	}
	done := followUpPayload[reducer.RebaseCompletedPayload](t, result, ingest.EventRebaseCompleted)
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != main2 || r.remoteBranchHead() != done.HeadSHA {
		t.Fatalf("parent %s, remote %s; want parent %s and remote %s", parent, r.remoteBranchHead(), main2, done.HeadSHA)
	}
}

func TestRebaseOrderFailures(t *testing.T) {
	r := newRebaseRepo(t)
	main2 := r.moveMain("other.txt", "from main\n")

	noGitHub := &deliveryEffects{worktree: r.app}
	effect := deliveryEffect(t, reducer.EffectRebaseOrder, reducer.RebaseOrderPayload{OrderID: "o1", Branch: "polaris/o1", BaseSHA: main2})
	if result := noGitHub.rebaseOrder(context.Background(), effect); !errors.Is(result.Err, errNoDeliveryRemote) {
		t.Fatalf("without GitHub: %+v, want errNoDeliveryRemote", result)
	}

	// The branch is gone with its worktree: recreating it would start the
	// order over from main.
	if err := r.app.Cleanup("o1", worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if err := r.app.DeleteBranch("polaris/o1"); err != nil {
		t.Fatalf("delete branch: %v", err)
	}
	result := r.rebase(main2)
	if result.Status != reducer.EffectResultFailed || result.Err == nil || !strings.Contains(result.Err.Error(), "not found") {
		t.Fatalf("missing branch: %+v, want a failure", result)
	}

	// Local changes stop a rebase without being a conflict.
	r2 := newRebaseRepo(t)
	r2.write(r2.worktree(), "feature.txt", "uncommitted\n")
	result = r2.rebase(r2.moveMain("other.txt", "x\n"))
	if result.Status != reducer.EffectResultFailed || result.FollowUp != nil {
		t.Fatalf("dirty worktree: %+v, want a failure without follow-up", result)
	}
}

// seedMain sets main's head on the fake GitHub's remote.
func (h *externalHarness) seedMain(head string) {
	h.gh.SetRemoteHead("main", head)
}

// TestMainAdvancedRebasesInReviewOrderAndReproves drives the loop: main
// moves on the remote, the in-review order is rebased, its proof runs
// again on the rebased branch, and it returns to review.
func TestMainAdvancedRebasesInReviewOrderAndReproves(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("R", state.OrderInReview, 11)
	h.seedMain("base")
	if !h.sync() {
		t.Fatal("first sight of main recorded nothing")
	}
	if h.l.canonical.MainHeadSHA != "base" || h.order("R").Delivery.SyncPending {
		t.Fatalf("main=%q sync=%v: an order already on main must not be rebased",
			h.l.canonical.MainHeadSHA, h.order("R").Delivery.SyncPending)
	}

	h.seedMain("main2")
	if !h.sync() {
		t.Fatal("main moving changed nothing")
	}
	if !h.order("R").Delivery.SyncPending {
		t.Fatal("in-review order not marked SyncPending")
	}
	h.syncIdle("same main head")

	runEffectsUntilIdle(t, h.l)
	name := orderWorktreeName("R")
	if want := []string{name + "@main2"}; !slices.Equal(h.wt.rebases, want) {
		t.Fatalf("rebases = %v, want %v", h.wt.rebases, want)
	}
	// The remote never had the branch, so the push leases it as absent.
	if callsOf(h.gh, "Fetch") != 1 || callsOf(h.gh, "PushLease") != 1 || !slices.Contains(h.gh.Calls(), "PushLease[polaris/R ]") {
		t.Fatalf("calls = %v, want one fetch and one leased push", h.gh.Calls())
	}
	order := h.order("R")
	if order.Status != state.OrderActive || order.Delivery.SyncPending ||
		order.Delivery.BaseSHA != "main2" || order.Delivery.HeadSHA != name+"-on-main2" {
		t.Fatalf("after rebase: status=%q delivery=%+v", order.Status, *order.Delivery)
	}
	if got := stageKeysOf(order); !slices.Equal(got, []string{"execute:completed", "test-proof:completed", "test-proof:pending"}) {
		t.Fatalf("stages = %v", got)
	}

	if err := h.l.emitEventChecked(ingest.EventStageCompleted, map[string]any{
		"order_id": "R", "stage_index": 2, "head_sha": name + "-on-main2",
	}); err != nil {
		t.Fatalf("stage_completed: %v", err)
	}
	h.requireStatus("R", state.OrderInReview)
	runEffectsUntilIdle(t, h.l)
	if callsOf(h.gh, "EditPR") != 1 {
		t.Fatalf("calls = %v, want the PR republished once", h.gh.Calls())
	}
}

func TestMainAdvancedConflictAddsResolve(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("S", state.OrderInReview, 12)
	h.l.canonical.MainHeadSHA = "base"
	h.wt.rebaseErr = &worktree.MergeConflictError{Branch: "polaris/S"}
	h.seedMain("main2")
	h.sync()
	runEffectsUntilIdle(t, h.l)

	order := h.order("S")
	if order.Status != state.OrderActive || order.Delivery.SyncPending || order.Delivery.BaseSHA != "base" {
		t.Fatalf("after conflict: status=%q delivery=%+v", order.Status, *order.Delivery)
	}
	if got := stageKeysOf(order); !slices.Equal(got, []string{"execute:completed", "test-proof:completed", "resolve:pending", "test-proof:pending"}) {
		t.Fatalf("stages = %v", got)
	}
	if callsOf(h.gh, "Push") != 0 || callsOf(h.gh, "PushLease") != 0 {
		t.Fatal("a conflicted rebase pushed")
	}
}

// TestLostRebaseReplannedOnRestore: a rebase_order whose result was lost
// leaves an order owing a rebase with nothing in the ledger. Restore plans
// it again; an order whose rebase is still queued is left alone.
func TestLostRebaseReplannedOnRestore(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("lost", state.OrderInReview, 17)
	h.addOrder("queued", state.OrderInReview, 18)
	h.l.canonical.MainHeadSHA = "base"
	h.seedMain("main2")
	h.sync()
	if !h.order("lost").Delivery.SyncPending || !h.order("queued").Delivery.SyncPending {
		t.Fatal("orders not marked SyncPending")
	}
	// Drop lost's rebase_order from the ledger, as a crash that lost the
	// record would.
	kept := reducer.NewEffectLedger()
	for _, record := range h.l.effectLedger.All() {
		if record.Effect.Type == reducer.EffectRebaseOrder && effectOrderID(record.Effect) == "lost" {
			continue
		}
		kept.Record(record.Effect)
	}
	h.l.effectLedger = kept
	if got := h.l.lostRebases(); !slices.Equal(got, []string{"lost"}) {
		t.Fatalf("lostRebases = %v, want [lost]", got)
	}

	if err := h.l.replanLostRebases(); err != nil {
		t.Fatalf("replan: %v", err)
	}
	if got := h.l.lostRebases(); len(got) != 0 {
		t.Fatalf("lostRebases after replan = %v", got)
	}
	runEffectsUntilIdle(t, h.l)
	for _, id := range []string{"lost", "queued"} {
		if order := h.order(id); order.Status != state.OrderActive || order.Delivery.SyncPending {
			t.Fatalf("%s after rebase: status=%q sync=%v", id, order.Status, order.Delivery.SyncPending)
		}
	}
	// Nothing left to re-plan: a second restore changes nothing.
	before := h.l.canonical.LastEventID
	if err := h.l.replanLostRebases(); err != nil || h.l.canonical.LastEventID != before {
		t.Fatalf("second replan: %v, changed=%v", err, h.l.canonical.LastEventID != before)
	}
}

// TestMainAdvancedReplansLostRebaseInPoll: the poll that sees main move
// also re-plans a rebase the ledger lost.
func TestMainAdvancedReplansLostRebaseInPoll(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("lost", state.OrderInReview, 19)
	order := h.order("lost")
	order.Delivery.SyncPending = true
	h.l.canonical.Orders["lost"] = order
	h.l.canonical.MainHeadSHA = "base"
	h.seedMain("main2")
	h.sync()
	if got := h.l.lostRebases(); len(got) != 0 {
		t.Fatalf("lostRebases after the poll = %v", got)
	}
	runEffectsUntilIdle(t, h.l)
	if want := []string{orderWorktreeName("lost") + "@main2"}; !slices.Equal(h.wt.rebases, want) {
		t.Fatalf("rebases = %v, want %v", h.wt.rebases, want)
	}
}

// TestPollSendsMainHeadOnlyWhenItChanges: an unchanged head is not sent
// again, so a quiet main never wakes the loop.
func TestPollSendsMainHeadOnlyWhenItChanges(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("A", state.OrderActive, 0)
	h.l.publishExternalTargets()
	h.seedMain("base")
	first := h.l.external.poll(context.Background(), nil)
	if first.MainHead != "base" {
		t.Fatalf("first poll head = %q, want base", first.MainHead)
	}
	// Until the loop applies it, the head is sent again.
	if got := h.l.external.poll(context.Background(), nil).MainHead; got != "base" {
		t.Fatalf("unapplied head = %q, want it sent again", got)
	}
	if err := h.l.applyExternalPoll(first); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := h.l.external.poll(context.Background(), nil); !got.empty() {
		t.Fatalf("applied head sent again: %+v", got)
	}
	h.seedMain("main2")
	if got := h.l.external.poll(context.Background(), nil).MainHead; got != "main2" {
		t.Fatalf("moved head = %q, want main2", got)
	}
}

// TestPRMergedAdvancesMainWithoutRemoteHead: when the poll can't read
// main, the merge commit of a PR it saw merge stands in for the new head.
func TestPRMergedAdvancesMainWithoutRemoteHead(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("M", state.OrderInReview, 13)
	h.addOrder("N", state.OrderInReview, 14)
	h.l.canonical.MainHeadSHA = "base"
	h.gh.errs["RemoteHead"] = errors.New("ls-remote failed")
	h.gh.UpdatePR(13, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = "merge-m"
	})

	h.sync()
	h.requireStatus("M", state.OrderCompleted)
	if h.l.canonical.MainHeadSHA != "merge-m" || !h.order("N").Delivery.SyncPending {
		t.Fatalf("main=%q, N sync=%v: want main at the merge and N rebasing",
			h.l.canonical.MainHeadSHA, h.order("N").Delivery.SyncPending)
	}
}

func TestPollReadsMainOnlyWhileAnOrderFollowsIt(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.seedMain("base")
	h.addOrder("L", state.OrderLanding, 15)
	h.sync()
	if n := callsOf(h.gh, "RemoteHead"); n != 0 {
		t.Fatalf("RemoteHead called %d times with only a landing order", n)
	}

	h.addOrder("A", state.OrderInReview, 16)
	h.sync()
	if n := callsOf(h.gh, "RemoteHead"); n != 1 {
		t.Fatalf("RemoteHead called %d times, want 1", n)
	}
}

func stageKeysOf(order state.OrderNode) []string {
	keys := make([]string, 0, len(order.Stages))
	for _, stage := range order.Stages {
		keys = append(keys, stage.TaskKey+":"+string(stage.Status))
	}
	return keys
}

// gitGitHub is the fake GitHub for PRs, with real git for the branch
// operations a rebase makes: fetch, push and the remote head.
type gitGitHub struct {
	*fakeGitHub
	git *github.Client
}

func (g gitGitHub) Push(ctx context.Context, branch string) error {
	if err := g.fakeGitHub.Push(ctx, branch); err != nil {
		return err
	}
	return g.git.Push(ctx, branch)
}

func (g gitGitHub) Fetch(ctx context.Context, base string) error {
	if err := g.fakeGitHub.Fetch(ctx, base); err != nil {
		return err
	}
	return g.git.Fetch(ctx, base)
}

func (g gitGitHub) PushLease(ctx context.Context, branch, expect string) error {
	return g.git.PushLease(ctx, branch, expect)
}

func (g gitGitHub) RemoteHead(ctx context.Context, base string) (string, error) {
	return g.git.RemoteHead(ctx, base)
}

// TestMainMovesUnderInReviewOrders is the phase's scenario on real git, with
// only GitHub's PR side faked: three orders are in review, and one is landed
// by hand. The poll sees the merge and main's new head; the order
// touching the same file conflicts and gets a resolve stage, the other is
// rebased and pushed, and both redo their proof before review.
func TestMainMovesUnderInReviewOrders(t *testing.T) {
	r := newRebaseRepo(t)
	h := newExternalHarness(t, state.RunModeSupervised)
	gh := gitGitHub{fakeGitHub: h.gh, git: r.effects.github.(*github.Client)}
	h.l.projectDir = r.project
	h.l.deps.Worktree = r.app
	h.l.deps.GitHub = gh
	h.l.external.github = gh
	h.l.effects = nil
	h.l.registerTrackerEffects()
	h.l.registerDeliveryEffects()

	base := r.git(r.project, "rev-parse", "main")
	h.l.canonical.MainHeadSHA = base
	// newRebaseRepo made o1, which edits feature.txt. o2 edits shared.txt,
	// and o3 edits shared.txt too, so landing o2 conflicts with o3.
	branches := map[string]string{"o1": "feature.txt", "o2": "shared.txt", "o3": "shared.txt"}
	for i, id := range []string{"o1", "o2", "o3"} {
		if id != "o1" {
			if err := r.app.Create(id, worktree.CreateOpts{Branch: "polaris/" + id}); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
			r.write(worktree.WorktreePath(r.project, id), branches[id], id+" edit\n")
			if _, err := r.app.CommitAll(id, "feat: work for "+id); err != nil {
				t.Fatalf("commit %s: %v", id, err)
			}
			if err := gh.git.Push(context.Background(), "polaris/"+id); err != nil {
				t.Fatalf("push %s: %v", id, err)
			}
		}
		h.addOrder(id, state.OrderInReview, 30+i)
		order := h.order(id)
		order.Delivery.BaseSHA = base
		order.Delivery.HeadSHA = r.git(worktree.WorktreePath(r.project, id), "rev-parse", "HEAD")
		h.l.canonical.Orders[id] = order
	}

	// Land o2 by hand: squash it onto main elsewhere and merge its PR.
	r.git(r.other, "fetch", "-q", "origin", "polaris/o2")
	r.git(r.other, "merge", "-q", "--squash", "FETCH_HEAD")
	r.git(r.other, "commit", "-q", "-m", "o2 (#31)")
	r.git(r.other, "push", "-q", "origin", "main")
	merged := r.git(r.other, "rev-parse", "HEAD")
	h.gh.UpdatePR(31, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = merged
	})

	h.sync()
	h.requireStatus("o2", state.OrderCompleted)
	if h.l.canonical.MainHeadSHA != merged {
		t.Fatalf("MainHeadSHA = %s, want the merge %s", h.l.canonical.MainHeadSHA, merged)
	}
	runEffectsUntilIdle(t, h.l)

	// o1 rebased cleanly onto the merge and was pushed.
	o1 := h.order("o1")
	o1Head := r.git(r.worktree(), "rev-parse", "HEAD")
	if o1.Status != state.OrderActive || o1.Delivery.BaseSHA != merged || o1.Delivery.HeadSHA != o1Head {
		t.Fatalf("o1: status=%q delivery=%+v, want active on %s at %s", o1.Status, *o1.Delivery, merged, o1Head)
	}
	if parent := r.git(r.worktree(), "rev-parse", "HEAD~1"); parent != merged {
		t.Fatalf("o1 parent = %s, want %s", parent, merged)
	}
	if r.remoteBranchHead() != o1Head {
		t.Fatal("o1's rebased branch was not pushed")
	}
	if got := stageKeysOf(o1); !slices.Equal(got, []string{"execute:completed", "test-proof:completed", "test-proof:pending"}) {
		t.Fatalf("o1 stages = %v", got)
	}

	// o3 conflicts with the merge: resolve, then fresh proof.
	o3 := h.order("o3")
	if o3.Status != state.OrderActive || o3.Delivery.SyncPending || o3.Delivery.BaseSHA != base {
		t.Fatalf("o3: status=%q delivery=%+v", o3.Status, *o3.Delivery)
	}
	if got := stageKeysOf(o3); !slices.Equal(got, []string{"execute:completed", "test-proof:completed", "resolve:pending", "test-proof:pending"}) {
		t.Fatalf("o3 stages = %v", got)
	}

	// o1's fresh proof brings it back to review.
	if err := h.l.emitEventChecked(ingest.EventStageCompleted, map[string]any{
		"order_id": "o1", "stage_index": 2, "head_sha": o1Head,
	}); err != nil {
		t.Fatalf("stage_completed: %v", err)
	}
	h.requireStatus("o1", state.OrderInReview)
}
