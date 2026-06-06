package github

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitEnv isolates test git runs from the developer's config.
var gitEnv = []string{
	"GIT_CONFIG_GLOBAL=/dev/null",
	"GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=Polaris Test",
	"GIT_AUTHOR_EMAIL=test@example.com",
	"GIT_COMMITTER_NAME=Polaris Test",
	"GIT_COMMITTER_EMAIL=test@example.com",
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newGitPair returns a clone and its bare origin, with one commit on main.
func newGitPair(t *testing.T) (clone, origin string) {
	t.Helper()
	root := t.TempDir()
	origin = filepath.Join(root, "origin.git")
	clone = filepath.Join(root, "clone")
	runGit(t, root, "init", "--bare", "--initial-branch=main", origin)
	runGit(t, root, "clone", origin, clone)
	runGit(t, clone, "checkout", "-B", "main")
	runGit(t, clone, "commit", "--allow-empty", "-m", "init")
	runGit(t, clone, "push", "origin", "main")
	return clone, origin
}

func gitClient(dir string) *Client {
	return &Client{Dir: dir, Env: gitEnv}
}

func TestPushAndRemoteHead(t *testing.T) {
	clone, _ := newGitPair(t)
	ctx := context.Background()
	client := gitClient(clone)

	runGit(t, clone, "checkout", "-b", "polaris/order-42")
	runGit(t, clone, "commit", "--allow-empty", "-m", "stage 1")
	if err := client.Push(ctx, "polaris/order-42"); err != nil {
		t.Fatalf("Push: %v", err)
	}

	local := runGit(t, clone, "rev-parse", "HEAD")
	if got := runGit(t, clone, "ls-remote", "origin", "refs/heads/polaris/order-42"); !strings.HasPrefix(got, local) {
		t.Fatalf("remote branch = %q, want %s", got, local)
	}

	head, err := client.RemoteHead(ctx, "polaris/order-42")
	if err != nil || head != local {
		t.Fatalf("RemoteHead = %q, %v; want %s", head, err, local)
	}

	mainSHA := runGit(t, clone, "rev-parse", "main")
	head, err = client.RemoteHead(ctx, "")
	if err != nil || head != mainSHA {
		t.Fatalf("RemoteHead(default base) = %q, %v; want %s", head, err, mainSHA)
	}
}

func TestPushRewritesOrderBranch(t *testing.T) {
	clone, _ := newGitPair(t)
	ctx := context.Background()
	client := gitClient(clone)

	runGit(t, clone, "checkout", "-b", "polaris/order-42")
	runGit(t, clone, "commit", "--allow-empty", "-m", "stage 1")
	if err := client.Push(ctx, "polaris/order-42"); err != nil {
		t.Fatalf("first Push: %v", err)
	}
	runGit(t, clone, "commit", "--amend", "--allow-empty", "-m", "stage 1 (rebased)")
	if err := client.Push(ctx, "polaris/order-42"); err != nil {
		t.Fatalf("Push after rewrite: %v", err)
	}
}

func TestPushRefusesWhenRemoteMovedUnseen(t *testing.T) {
	clone, origin := newGitPair(t)
	ctx := context.Background()
	client := gitClient(clone)

	runGit(t, clone, "checkout", "-b", "polaris/order-42")
	runGit(t, clone, "commit", "--allow-empty", "-m", "stage 1")
	if err := client.Push(ctx, "polaris/order-42"); err != nil {
		t.Fatalf("first Push: %v", err)
	}

	// Someone else pushes to the order branch; this clone never fetches it.
	other := filepath.Join(t.TempDir(), "other")
	runGit(t, filepath.Dir(other), "clone", "--branch", "polaris/order-42", origin, other)
	runGit(t, other, "commit", "--allow-empty", "-m", "outside change")
	runGit(t, other, "push", "origin", "polaris/order-42")

	runGit(t, clone, "commit", "--amend", "--allow-empty", "-m", "stage 1 (rewritten)")
	err := client.Push(ctx, "polaris/order-42")
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) {
		t.Fatalf("Push err = %v, want *CommandError from a stale lease", err)
	}
	if cmdErr.Args[0] != "git" || cmdErr.Args[1] != "push" || cmdErr.Args[2] != "--force-with-lease" {
		t.Fatalf("Push argv = %q", cmdErr.Args)
	}
	if !strings.Contains(cmdErr.Stderr, "stale info") {
		t.Fatalf("Push stderr = %q, want a stale-lease rejection", cmdErr.Stderr)
	}
}

func TestPushUsesConfiguredRemote(t *testing.T) {
	clone, origin := newGitPair(t)
	runGit(t, clone, "remote", "add", "upstream", origin)
	client := gitClient(clone)
	client.Remote = "upstream"

	runGit(t, clone, "checkout", "-b", "feature")
	runGit(t, clone, "commit", "--allow-empty", "-m", "x")
	if err := client.Push(context.Background(), "feature"); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if _, err := client.RemoteHead(context.Background(), "feature"); err != nil {
		t.Fatalf("RemoteHead via upstream: %v", err)
	}
}

func TestRemoteHeadMissingBranch(t *testing.T) {
	clone, _ := newGitPair(t)

	_, err := gitClient(clone).RemoteHead(context.Background(), "does-not-exist")
	if !errors.Is(err, ErrRemoteRefNotFound) {
		t.Fatalf("err = %v, want ErrRemoteRefNotFound", err)
	}
}

func TestFetchBringsInRemoteBase(t *testing.T) {
	clone, origin := newGitPair(t)

	// main moves in another clone; this clone has not seen the commit.
	other := filepath.Join(t.TempDir(), "other")
	runGit(t, filepath.Dir(other), "clone", origin, other)
	runGit(t, other, "commit", "--allow-empty", "-m", "merged elsewhere")
	runGit(t, other, "push", "origin", "main")
	moved := runGit(t, other, "rev-parse", "HEAD")

	if err := gitClient(clone).Fetch(context.Background(), ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := runGit(t, clone, "rev-parse", "origin/main"); got != moved {
		t.Fatalf("origin/main = %s, want %s", got, moved)
	}
	if got := runGit(t, clone, "cat-file", "-t", moved); got != "commit" {
		t.Fatalf("fetched commit type = %q", got)
	}
}

func TestPushLeaseChecksTheNamedCommit(t *testing.T) {
	clone, _ := newGitPair(t)
	ctx := context.Background()
	client := gitClient(clone)

	runGit(t, clone, "checkout", "-b", "polaris/order-42")
	runGit(t, clone, "commit", "--allow-empty", "-m", "stage 1")
	first := runGit(t, clone, "rev-parse", "HEAD")
	// An empty lease creates the branch only while the remote lacks it.
	if err := client.PushLease(ctx, "polaris/order-42", ""); err != nil {
		t.Fatalf("PushLease new branch: %v", err)
	}
	runGit(t, clone, "commit", "--amend", "--allow-empty", "-m", "stage 1 (rebased)")
	if err := client.PushLease(ctx, "polaris/order-42", ""); err == nil {
		t.Fatal("empty lease overwrote an existing remote branch")
	}

	stale := strings.Repeat("0", 40)
	if err := client.PushLease(ctx, "polaris/order-42", stale); err == nil {
		t.Fatal("lease on a commit the remote is not at succeeded")
	}
	if err := client.PushLease(ctx, "polaris/order-42", first); err != nil {
		t.Fatalf("PushLease at the remote's commit: %v", err)
	}
	if got := runGit(t, clone, "ls-remote", "origin", "refs/heads/polaris/order-42"); !strings.HasPrefix(got, runGit(t, clone, "rev-parse", "HEAD")) {
		t.Fatalf("remote = %q, want the rewritten head", got)
	}
	if err := client.PushLease(ctx, "polaris/order-42", "main"); err == nil {
		t.Fatal("PushLease accepted a lease that is not a SHA")
	}
}

func TestFetchRejectsBadBranch(t *testing.T) {
	if err := gitClient(t.TempDir()).Fetch(context.Background(), "-f"); err == nil {
		t.Fatal("Fetch accepted a branch starting with '-'")
	}
}

func TestPushRejectsBadBranch(t *testing.T) {
	for _, branch := range []string{"", "-f", "has space"} {
		if err := gitClient(t.TempDir()).Push(context.Background(), branch); err == nil {
			t.Errorf("Push(%q) accepted an invalid branch", branch)
		}
	}
}
