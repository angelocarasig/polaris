package enforce

import (
	"context"
	"strings"
	"testing"
)

// TestCheckCommitsFindsBadMessages checks every commit since base: one
// that breaks the one-line format, and one with a body and an AI trailer,
// are findings; a good one is not, nor is the base commit itself.
func TestCheckCommitsFindsBadMessages(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	commit := func(message string) string {
		t.Helper()
		git(t, repo, "commit", "-q", "--allow-empty", "-m", message)
		return git(t, repo, "rev-parse", "HEAD")
	}
	base := commit("Base commit.")
	commit("feat: add pinch zoom")
	bad := commit("Fix: Zoom is broken.")
	trailer := commit("feat: add pan\n\nCo-Authored-By: Claude <noreply@anthropic.com>")

	findings, err := CheckCommits(context.Background(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings = %+v, want the two bad commits", findings)
	}
	if findings[0].SHA != bad || !strings.Contains(findings[0].Problem, "not in the form") {
		t.Fatalf("first finding = %+v, want %s's format", findings[0], bad)
	}
	if findings[1].SHA != trailer || !strings.Contains(findings[1].Problem, "more than one line") || !strings.Contains(findings[1].Problem, "claude") {
		t.Fatalf("second finding = %+v, want %s's body and its AI mention", findings[1], trailer)
	}

	if _, err := CheckCommits(context.Background(), repo, "0123456789abcdef0123456789abcdef01234567"); err == nil {
		t.Fatal("an unknown base was accepted")
	}
}

// TestCheckCommitsSkipsMerges leaves merge commits alone, as Polaris
// writes one for each merged sub-branch, and still checks the commits a
// merge brings in.
func TestCheckCommitsSkipsMerges(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "order")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "Base commit.")
	base := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "-b", "order--a")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "feat: add pinch zoom")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "Zoom fix.")
	bad := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "order")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "test: cover zoom")
	git(t, repo, "merge", "-q", "--no-ff", "-m", "Merge branch 'order--a'", "order--a")

	findings, err := CheckCommits(context.Background(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].SHA != bad {
		t.Fatalf("findings = %+v, want only the merged-in %s, not the merge", findings, bad)
	}
}
