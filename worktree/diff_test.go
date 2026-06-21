package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// diffRepo is a throwaway git repository for diff tests.
type diffRepo struct {
	t   *testing.T
	dir string
}

func newDiffRepo(t *testing.T, dir string) *diffRepo {
	t.Helper()
	return &diffRepo{t: t, dir: dir}
}

// tempGitDir returns a directory removed after the test. It uses
// os.MkdirTemp instead of t.TempDir() because git background processes on
// macOS can race with TempDir cleanup, failing the test.
func tempGitDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "TestDiffWorktree-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func (r *diffRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@test.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *diffRepo) commit(name, content, msg string) string {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "--", name)
	r.git("commit", "-q", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r *diffRepo) init() {
	r.t.Helper()
	r.git("init", "-q", "-b", "main")
	r.git("config", "gc.auto", "0")
	r.git("config", "core.fsmonitor", "false")
}

func TestDiffWorktreeFromBaseSHA(t *testing.T) {
	repo := newDiffRepo(t, tempGitDir(t))
	repo.init()
	base := repo.commit("README.md", strings.Repeat("line\n", 20), "initial commit")
	repo.git("checkout", "-q", "-b", "feature")
	first := repo.commit("new.txt", "new file\n", "add new.txt")
	if err := os.Mkdir(filepath.Join(repo.dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo.git("mv", "README.md", "docs/README.md")
	repo.git("commit", "-q", "-m", "move readme")

	result, err := DiffWorktree(t.Context(), repo.dir, base)
	if err != nil {
		t.Fatalf("DiffWorktree: %v", err)
	}
	for _, want := range []string{"diff --git a/new.txt b/new.txt", "+new file", "rename from README.md", "rename to docs/README.md"} {
		if !strings.Contains(result.Diff, want) {
			t.Errorf("diff missing %q, got:\n%s", want, result.Diff)
		}
	}

	// A later base leaves out what came before it.
	result, err = DiffWorktree(t.Context(), repo.dir, first)
	if err != nil {
		t.Fatalf("DiffWorktree from %s: %v", first, err)
	}
	if strings.Contains(result.Diff, "new.txt") || !strings.Contains(result.Diff, "rename to docs/README.md") {
		t.Errorf("diff from the later base = %s, want only the rename", result.Diff)
	}
}

// Without a base SHA the diff starts at the merge base with origin's default
// branch, not local main, which goes stale when PRs merge on GitHub.
func TestDiffWorktreeFallsBackToOriginMergeBase(t *testing.T) {
	origin := newDiffRepo(t, tempGitDir(t))
	origin.init()
	origin.commit("README.md", "# hello\n", "initial commit")

	clone := newDiffRepo(t, tempGitDir(t))
	clone.git("clone", "-q", origin.dir, ".")

	// Another PR merges on GitHub; local main never pulls it.
	origin.commit("merged.txt", "merged elsewhere\n", "merge another PR")
	clone.git("fetch", "-q", "origin")
	clone.git("checkout", "-q", "-b", "feature", "origin/main")
	clone.commit("new.txt", "new file\n", "add new.txt")

	result, err := DiffWorktree(t.Context(), clone.dir, "")
	if err != nil {
		t.Fatalf("DiffWorktree: %v", err)
	}
	if !strings.Contains(result.Diff, "new.txt") {
		t.Errorf("diff missing the branch's change, got:\n%s", result.Diff)
	}
	if strings.Contains(result.Diff, "merged.txt") {
		t.Errorf("diff includes a change already on origin/main, got:\n%s", result.Diff)
	}
}

// Past the cap the diff stops at its last whole line and is marked
// truncated; under it nothing is cut.
func TestDiffWorktreeTruncatesAtCap(t *testing.T) {
	repo := newDiffRepo(t, tempGitDir(t))
	repo.init()
	base := repo.commit("README.md", "# hello\n", "initial commit")
	repo.commit("big.txt", strings.Repeat("a generated line of text\n", 5000), "add big file")

	const limit = 1024
	result, err := diffWorktree(t.Context(), repo.dir, base, limit)
	if err != nil {
		t.Fatalf("diffWorktree: %v", err)
	}
	if !result.Truncated {
		t.Fatal("Truncated = false, want true past the cap")
	}
	if len(result.Diff) > limit || !strings.HasSuffix(result.Diff, "\n") {
		t.Fatalf("diff is %d bytes ending %q, want at most %d bytes cut at a line end",
			len(result.Diff), result.Diff[len(result.Diff)-10:], limit)
	}
	if !strings.HasPrefix(result.Diff, "diff --git a/big.txt b/big.txt") {
		t.Fatalf("diff starts %q, want the file header", result.Diff[:40])
	}

	full, err := DiffWorktree(t.Context(), repo.dir, base)
	if err != nil {
		t.Fatalf("DiffWorktree: %v", err)
	}
	if full.Truncated || !strings.Contains(full.Diff, "+a generated line of text") || len(full.Diff) <= limit {
		t.Fatalf("uncapped diff: truncated=%v, %d bytes; want the whole diff", full.Truncated, len(full.Diff))
	}
}

func TestDiffWorktreeRejectsNonSHABase(t *testing.T) {
	repo := newDiffRepo(t, tempGitDir(t))
	repo.init()
	repo.commit("README.md", "# hello\n", "initial commit")

	for _, base := range []string{"--output=/tmp/pwned", "main", "HEAD~1", "ABCDEF0", "abc"} {
		if _, err := DiffWorktree(t.Context(), repo.dir, base); !errors.Is(err, ErrInvalidBaseSHA) {
			t.Errorf("base %q: err = %v, want ErrInvalidBaseSHA", base, err)
		}
	}
}

func TestDiffWorktree_NonexistentPath(t *testing.T) {
	_, err := DiffWorktree(t.Context(), "/nonexistent/path/does/not/exist", "")
	if err == nil {
		t.Fatal("expected error for nonexistent path")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error should mention 'not found', got: %v", err)
	}
}
