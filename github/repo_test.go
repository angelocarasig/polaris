package github

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRepoFromRemoteURL(t *testing.T) {
	t.Parallel()
	valid := map[string]string{
		"https://github.com/angelocarasig/sandbox.git":      "angelocarasig/sandbox",
		"https://github.com/angelocarasig/sandbox":          "angelocarasig/sandbox",
		"https://github.com/angelocarasig/sandbox/":         "angelocarasig/sandbox",
		"https://user:token@github.com/o/r.git":             "o/r",
		"ssh://git@github.com/angelocarasig/sandbox.git":    "angelocarasig/sandbox",
		"ssh://git@github.com:22/angelocarasig/sandbox.git": "angelocarasig/sandbox",
		"git@github.com:angelocarasig/sandbox.git":          "angelocarasig/sandbox",
		"github.com:o/r":                 "o/r",
		"git://github.com/o/r.git":       "o/r",
		"  https://GitHub.com/o/r.git\n": "o/r",
	}
	for raw, want := range valid {
		got, err := RepoFromRemoteURL(raw)
		if err != nil || got != want {
			t.Errorf("RepoFromRemoteURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	invalid := []string{
		"",
		"/tmp/origin.git",
		"../origin.git",
		"file:///tmp/origin.git",
		"https://gitlab.com/o/r.git",
		"git@gitlab.com:o/r.git",
		"https://github.com/o",
		"https://github.com/o/r/extra",
	}
	for _, raw := range invalid {
		if got, err := RepoFromRemoteURL(raw); !errors.Is(err, ErrNotGitHubRemote) {
			t.Errorf("RepoFromRemoteURL(%q) = %q, %v; want ErrNotGitHubRemote", raw, got, err)
		}
	}
}

func TestRepoWebURL(t *testing.T) {
	t.Parallel()
	for remote, want := range map[string]string{
		"git@github.com:acme/app.git":      "https://github.com/acme/app",
		"https://x:tok@github.com/o/r.git": "https://github.com/o/r",
	} {
		repo, err := RepoFromRemoteURL(remote)
		if err != nil {
			t.Fatalf("RepoFromRemoteURL(%q): %v", remote, err)
		}
		if got := RepoWebURL(repo); got != want {
			t.Errorf("RepoWebURL(%q) = %q, want %q", repo, got, want)
		}
	}
	if got := RepoWebURL(""); got != "" {
		t.Errorf("RepoWebURL(\"\") = %q, want empty", got)
	}
}

func TestRemoteURLErrorsNeverShowCredentials(t *testing.T) {
	t.Parallel()
	const token = "ghp_SECRET123"
	for _, raw := range []string{
		"https://oauth2:" + token + "@gitlab.example.com/o/r.git",
		"https://" + token + "@gitlab.example.com/o/r.git",
		"https://oauth2:" + token + "@github.com/o",
		"ssh://git:" + token + "@example.com/o/r.git",
		"https://x:" + token + "@%zz/bad",
		"user:" + token + "@example.com:o/r.git",
	} {
		_, err := RepoFromRemoteURL(raw)
		if err == nil {
			t.Fatalf("RepoFromRemoteURL(%q): want error", raw)
		}
		if strings.Contains(err.Error(), token) {
			t.Errorf("error %q shows the token", err)
		}
		if got := RedactRemoteURL(raw); strings.Contains(got, token) {
			t.Errorf("RedactRemoteURL(%q) = %q shows the token", raw, got)
		}
	}
	if got := RedactRemoteURL("https://oauth2:" + token + "@gitlab.example.com/o/r.git"); got != "https://gitlab.example.com/o/r.git" {
		t.Errorf("redacted = %q", got)
	}
	if got := RedactRemoteURL("git@github.com:o/r.git"); got != "github.com:o/r.git" {
		t.Errorf("redacted scp = %q", got)
	}
}

func TestRemoteURL(t *testing.T) {
	clone, origin := newGitPair(t)
	client := gitClient(clone)
	got, err := client.RemoteURL(context.Background())
	if err != nil || got != origin {
		t.Fatalf("RemoteURL = %q, %v; want %q", got, err, origin)
	}
	client.Remote = "upstream"
	if _, err := client.RemoteURL(context.Background()); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("RemoteURL for a missing remote = %v, want ErrNoRemote", err)
	}
	outside := gitClient(t.TempDir())
	if _, err := outside.RemoteURL(context.Background()); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("RemoteURL outside a checkout = %v, want ErrNoRemote", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.RemoteURL(ctx); err == nil || errors.Is(err, ErrNoRemote) {
		t.Fatalf("RemoteURL with a cancelled context = %v, want a non-ErrNoRemote error", err)
	}
}

func TestRepoPinsEveryGHCall(t *testing.T) {
	f := newFakeGH(t, `  "pr create "*) echo "`+prURL+`" ;;
  "pr list "*) echo '[]' ;;
  "pr view 7 --json body "*) echo '{"body":"hi"}' ;;`)
	f.client.Repo = "angelocarasig/sandbox"
	ctx := context.Background()

	if _, err := f.client.CreatePR(ctx, CreatePRInput{Branch: "b", Title: "T", BodyFile: "body.md"}); err != nil {
		t.Fatalf("CreatePR: %v", err)
	}
	if err := f.client.MarkReady(ctx, 7); err != nil {
		t.Fatalf("MarkReady: %v", err)
	}
	if _, _, err := f.client.PRForBranch(ctx, "b"); err != nil {
		t.Fatalf("PRForBranch: %v", err)
	}
	if err := f.client.DeleteRemoteBranch(ctx, "b"); err != nil {
		t.Fatalf("DeleteRemoteBranch: %v", err)
	}
	if body, err := f.client.PRBody(ctx, 7); err != nil || body != "hi" {
		t.Fatalf("PRBody = %q, %v", body, err)
	}
	if err := f.client.checkPermission(ctx); err == nil {
		t.Fatal("checkPermission with empty output: want decode error")
	}

	calls := f.calls()
	want := [][]string{
		{"pr", "create", "--head", "b", "--base", "main", "--title", "T", "--body-file", "body.md", "--repo", "angelocarasig/sandbox"},
		{"pr", "ready", "7", "--repo", "angelocarasig/sandbox"},
		{"pr", "list", "--head", "b", "--state", "all", "--json", "number,url,state,headRefOid,isDraft", "--limit", "1", "--repo", "angelocarasig/sandbox"},
		{"api", "-X", "DELETE", "repos/angelocarasig/sandbox/git/refs/heads/b"},
		{"pr", "view", "7", "--json", "body", "--repo", "angelocarasig/sandbox"},
		{"repo", "view", "angelocarasig/sandbox", "--json", "viewerPermission"},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %q, want %d", calls, len(want))
	}
	for i := range want {
		assertArgs(t, calls[i], want[i])
	}
}

func TestBranchNameValidation(t *testing.T) {
	f := newFakeGH(t, "")
	ctx := context.Background()
	for _, branch := range []string{"", "-x", "a b", "../../refs/x", "feature/..x"} {
		if err := f.client.DeleteRemoteBranch(ctx, branch); err == nil {
			t.Errorf("DeleteRemoteBranch(%q): want error", branch)
		}
		if err := f.client.Push(ctx, branch); err == nil {
			t.Errorf("Push(%q): want error", branch)
		}
	}
	f.noCalls()
}

func TestPRBodyDecodeError(t *testing.T) {
	f := newFakeGH(t, `  "pr view 7 --json body") echo 'not json' ;;`)
	if _, err := f.client.PRBody(context.Background(), 7); err == nil {
		t.Fatal("PRBody with bad JSON: want error")
	}
}
