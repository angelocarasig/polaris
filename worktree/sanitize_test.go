package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sanitizeRepo is a repo with an order worktree on polaris/order-s, branched
// from main at base.
type sanitizeRepo struct {
	app      *App
	dir, wt  string
	base     string
	worktree string
	branch   string
}

func newSanitizeRepo(t *testing.T) sanitizeRepo {
	t.Helper()
	skipWorktreeIntegrationShort(t)
	dir := setupTestRepo(t)
	app := &App{Root: dir, Quiet: true}
	if err := app.Create("order-s", CreateOpts{Branch: "polaris/order-s"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return sanitizeRepo{
		app:      app,
		dir:      dir,
		wt:       WorktreePath(dir, "order-s"),
		base:     gitOutputIn(t, dir, "rev-parse", "HEAD"),
		worktree: "order-s",
		branch:   "polaris/order-s",
	}
}

// commit writes file=content and commits it with message, as written.
func (r sanitizeRepo) commit(t *testing.T, file, content, message string) string {
	t.Helper()
	writeFile(t, filepath.Join(r.wt, file), content)
	runGitIn(t, r.wt, "add", "-A")
	msgFile := filepath.Join(t.TempDir(), "msg")
	if err := os.WriteFile(msgFile, []byte(message), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, r.wt, "commit", "-q", "--cleanup=verbatim", "-F", msgFile)
	return gitOutputIn(t, r.wt, "rev-parse", "HEAD")
}

func (r sanitizeRepo) messages(t *testing.T) []string {
	t.Helper()
	out := gitOutputIn(t, r.wt, "log", "--format=%B%x00", r.base+"..HEAD")
	var msgs []string
	for _, m := range strings.Split(out, "\x00") {
		if m = strings.TrimSpace(m); m != "" {
			msgs = append(msgs, m)
		}
	}
	return msgs
}

func TestSanitizeMessagesRewritesAttribution(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	r.commit(t, "a.txt", "a", "feat: add a\n\nBody text.\n\nCo-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>\n")
	r.commit(t, "b.txt", "b", "fix: handle b\n")
	before := r.commit(t, "c.txt", "c", "docs: describe c\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\nClaude-Session: https://claude.ai/code/session_1\nSigned-off-by: T <t@example.com>\n")
	authorBefore := gitOutputIn(t, r.wt, "log", "--format=%an <%ae> %ad|%cn <%ce> %cd", r.base+"..HEAD")
	treeBefore := gitOutputIn(t, r.wt, "rev-parse", "HEAD^{tree}")

	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if res.Before != before || res.Head == before || res.Rewritten != 2 {
		t.Fatalf("result = %+v, want 2 rewrites from %s", res, before)
	}
	if head := gitOutputIn(t, r.wt, "rev-parse", "HEAD"); head != res.Head {
		t.Fatalf("worktree HEAD = %s, want %s", head, res.Head)
	}
	if branch := gitOutputIn(t, r.wt, "branch", "--show-current"); branch != "polaris/order-s" {
		t.Fatalf("branch = %q, want polaris/order-s still checked out", branch)
	}
	want := []string{"docs: describe c", "fix: handle b", "feat: add a"}
	if got := r.messages(t); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages = %q, want %q", got, want)
	}
	// Only messages changed: same tree, an empty diff, same identities.
	if tree := gitOutputIn(t, r.wt, "rev-parse", "HEAD^{tree}"); tree != treeBefore {
		t.Fatalf("tree = %s, want %s", tree, treeBefore)
	}
	if diff := gitOutputIn(t, r.wt, "diff", before, res.Head); diff != "" {
		t.Fatalf("git diff old new = %q, want empty", diff)
	}
	if got := gitOutputIn(t, r.wt, "log", "--format=%an <%ae> %ad|%cn <%ce> %cd", r.base+"..HEAD"); got != authorBefore {
		t.Fatalf("identities = %q, want %q", got, authorBefore)
	}
	if status := gitOutputIn(t, r.wt, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree dirty after the rewrite: %q", status)
	}
	if len(res.Flagged) != 0 {
		t.Fatalf("flagged = %+v, want none", res.Flagged)
	}

	// Idempotent: a second run finds nothing to do.
	again, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err != nil {
		t.Fatalf("SanitizeMessages again: %v", err)
	}
	if again.Head != res.Head || again.Before != res.Head || again.Rewritten != 0 {
		t.Fatalf("second run = %+v, want no change at %s", again, res.Head)
	}
}

func TestSanitizeMessagesLeavesCleanCommitsAlone(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	r.commit(t, "a.txt", "a", "feat: add a\n")
	head := r.commit(t, "b.txt", "b", "fix: handle b\n")
	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if res.Head != head || res.Rewritten != 0 {
		t.Fatalf("result = %+v, want untouched head %s", res, head)
	}
}

func TestSanitizeMessagesKeepsCleanPrefixAndBase(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	clean := r.commit(t, "a.txt", "a", "feat: add a\n")
	r.commit(t, "b.txt", "b", "fix: handle b\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n")
	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base, "", "refs/remotes/missing/main")
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if res.Rewritten != 1 {
		t.Fatalf("rewritten = %d, want 1", res.Rewritten)
	}
	if parent := gitOutputIn(t, r.wt, "rev-parse", "HEAD^"); parent != clean {
		t.Fatalf("parent = %s, want the clean commit %s kept", parent, clean)
	}
	if got := gitOutputIn(t, r.dir, "rev-parse", "main"); got != r.base {
		t.Fatalf("main moved to %s", got)
	}
}

func TestSanitizeMessagesFlagsAIMentionInSubject(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	r.commit(t, "a.txt", "a", "feat: add claude integration notes\n\nCo-Authored-By: x <x@example.com>\n")
	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if len(res.Flagged) != 1 || res.Flagged[0].SHA != res.Head || res.Flagged[0].Mentions[0] != "claude" {
		t.Fatalf("flagged = %+v, want the head flagged for claude", res.Flagged)
	}
	if got := r.messages(t); len(got) != 1 || got[0] != "feat: add claude integration notes" {
		t.Fatalf("messages = %q, want the subject kept as written", got)
	}
}

// TestSanitizeMessagesRemapsMergeParents checks a merge commit inside the
// range: both parents point at the rewritten commits, and every rewritten
// commit keeps its tree.
func TestSanitizeMessagesRemapsMergeParents(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	trailer := "\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n"
	first := r.commit(t, "a.txt", "a", "feat: add a"+trailer)
	runGitIn(t, r.wt, "checkout", "-q", "-b", "side", r.base)
	side := r.commit(t, "b.txt", "b", "feat: add b"+trailer)
	runGitIn(t, r.wt, "checkout", "-q", r.branch)
	runGitIn(t, r.wt, "merge", "-q", "--no-ff", "--no-edit", "-m", "chore: merge side\n\nSigned-off-by: T <t@example.com>", "side")
	merge := gitOutputIn(t, r.wt, "rev-parse", "HEAD")
	trees := map[string]string{}
	for _, sha := range []string{first, side, merge} {
		trees[sha] = gitOutputIn(t, r.wt, "rev-parse", sha+"^{tree}")
	}

	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err != nil {
		t.Fatalf("SanitizeMessages: %v", err)
	}
	if res.Rewritten != 3 {
		t.Fatalf("rewritten = %d, want 3", res.Rewritten)
	}
	parents := strings.Fields(gitOutputIn(t, r.wt, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(parents) != 3 {
		t.Fatalf("head %v is not a two-parent merge", parents)
	}
	newFirst, newSide := parents[1], parents[2]
	if newFirst == first || newSide == side {
		t.Fatalf("merge parents %s %s not remapped from %s %s", newFirst, newSide, first, side)
	}
	for old, rewritten := range map[string]string{first: newFirst, side: newSide, merge: res.Head} {
		if tree := gitOutputIn(t, r.wt, "rev-parse", rewritten+"^{tree}"); tree != trees[old] {
			t.Errorf("%s rewritten as %s with tree %s, want %s", old, rewritten, tree, trees[old])
		}
		if msg := gitOutputIn(t, r.wt, "log", "-1", "--format=%B", rewritten); strings.Contains(msg, "\n") {
			t.Errorf("%s message %q has more than one line", rewritten, msg)
		}
	}
	if parent := gitOutputIn(t, r.wt, "rev-parse", newFirst+"^"); parent != r.base {
		t.Fatalf("rewritten first commit's parent = %s, want base %s", parent, r.base)
	}
	if parent := gitOutputIn(t, r.wt, "rev-parse", newSide+"^"); parent != r.base {
		t.Fatalf("rewritten side commit's parent = %s, want base %s", parent, r.base)
	}
}

// TestSanitizeMessagesFailsWhenBranchMoves checks the update-ref
// compare-and-swap: a branch that moves during the rewrite is left where it
// moved to, and the sanitizer fails.
func TestSanitizeMessagesFailsWhenBranchMoves(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	r.commit(t, "a.txt", "a", "feat: add a\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n")
	moved := r.commit(t, "b.txt", "b", "fix: add b\n")
	runGitIn(t, r.wt, "reset", "-q", "--hard", "HEAD^")
	r.app.beforeUpdateRef = func() {
		runGitIn(t, r.wt, "update-ref", "refs/heads/"+r.branch, moved)
	}

	res, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if err == nil {
		t.Fatalf("SanitizeMessages = %+v, want an error after the branch moved", res)
	}
	if got := gitOutputIn(t, r.wt, "rev-parse", "refs/heads/"+r.branch); got != moved {
		t.Fatalf("branch = %s, want it left at %s", got, moved)
	}
	if msg := gitOutputIn(t, r.wt, "log", "-1", "--format=%B", moved+"^"); !strings.Contains(msg, "Co-Authored-By") {
		t.Fatalf("history under the moved branch was rewritten: %q", msg)
	}
}

func TestSanitizeMessagesRefusesOtherBranch(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	runGitIn(t, r.wt, "checkout", "-q", "-b", "other")
	head := r.commit(t, "a.txt", "a", "feat: add a\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n")
	_, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base)
	if !errors.Is(err, ErrBranchMismatch) {
		t.Fatalf("SanitizeMessages on another branch = %v, want ErrBranchMismatch", err)
	}
	if got := gitOutputIn(t, r.wt, "rev-parse", "HEAD"); got != head {
		t.Fatalf("other branch moved to %s, want %s", got, head)
	}
}

func TestSanitizeMessagesRefusesDetachedHead(t *testing.T) {
	t.Parallel()
	r := newSanitizeRepo(t)
	r.commit(t, "a.txt", "a", "feat: add a\n\nbody\n")
	runGitIn(t, r.wt, "checkout", "-q", "--detach")
	if _, err := r.app.SanitizeMessages(r.worktree, r.branch, r.base); err == nil || !strings.Contains(err.Error(), "no branch checked out") {
		t.Fatalf("SanitizeMessages on a detached head = %v, want no branch checked out", err)
	}
}
