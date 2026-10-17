package snapshot

import (
	"path/filepath"
	"testing"

	"github.com/angelocarasig/polaris/proof"
	"github.com/angelocarasig/polaris/worktree"
)

// TestProofStaysFreshAfterMessageRewrite checks that proof stamped at a
// commit whose message Polaris later rewrites (removing AI attribution)
// stays current at the rewritten head: the rewrite keeps every tree, and
// staleness is decided by the diff between the two commits, not their SHAs.
func TestProofStaysFreshAfterMessageRewrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	base := commitFiles(t, dir, map[string]string{"main.go": "package main\n"})

	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	if err := app.Create("o1", worktree.CreateOpts{Branch: "polaris/o1"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	wt := worktree.WorktreePath(dir, "o1")
	writeRepoFile(t, filepath.Join(wt, "feature.go"), "package main\n\nfunc feature() {}\n")
	runGit(t, wt, "add", "-A")
	runGit(t, wt, "commit", "-q", "-m", "feat: add feature", "-m", "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>")
	stamped := runGit(t, wt, "rev-parse", "HEAD")

	res, err := app.SanitizeMessages("o1", "polaris/o1", base)
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if res.Head == stamped {
		t.Fatal("the commit was not rewritten")
	}
	checker := &staleChecker{cache: map[staleKey]bool{}}
	if checker.isStale(wt, proof.KindTests, stamped, res.Head) {
		t.Fatal("proof stamped before the message rewrite is stale at the rewritten head")
	}

	// A real code change after the rewrite still makes it stale.
	writeRepoFile(t, filepath.Join(wt, "feature.go"), "package main\n\nfunc feature() { println() }\n")
	runGit(t, wt, "commit", "-q", "-am", "fix: print in feature")
	if !checker.isStale(wt, proof.KindTests, stamped, runGit(t, wt, "rev-parse", "HEAD")) {
		t.Fatal("a code change after the rewrite left the proof current")
	}
}
