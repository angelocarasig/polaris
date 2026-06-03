package loop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
)

// gitInit makes dir a git repository with remote origin at url, if url is
// non-empty.
func gitInit(t *testing.T, dir, url string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if url != "" {
		run("remote", "add", "origin", url)
	}
}

// fakeGHOnPath puts a #!/bin/sh gh on PATH that logs its arguments and runs
// the given `case "$*" in` arms. It never contacts GitHub.
func fakeGHOnPath(t *testing.T, arms string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "gh.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$*\" in\n" + arms + "\n  *) exit 0 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

const passingGH = `  "--version") echo "gh version 2.104.0 (2026-01-01)" ;;
  "repo view "*) echo '{"viewerPermission":"WRITE"}' ;;`

func TestStartGitHubWithoutRemoteSkipsChecks(t *testing.T) {
	log := fakeGHOnPath(t, passingGH)
	for name, dir := range map[string]string{"not a repo": t.TempDir(), "no remote": t.TempDir()} {
		if name == "no remote" {
			gitInit(t, dir, "")
		}
		client, err := StartGitHub(context.Background(), dir, config.DefaultConfig(), quietLogger())
		if err != nil || client != nil {
			t.Fatalf("%s: StartGitHub = %v, %v; want nil, nil", name, client, err)
		}
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("gh ran for a project without a delivery remote")
	}
}

func TestStartGitHubNonGitHubRemoteDisablesDelivery(t *testing.T) {
	const token = "glpat-SECRET"
	log := fakeGHOnPath(t, passingGH)
	for _, remote := range []string{"/srv/git/app.git", "https://oauth2:" + token + "@gitlab.example.com/o/r.git"} {
		dir := t.TempDir()
		gitInit(t, dir, remote)
		var logs strings.Builder
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		client, err := StartGitHub(context.Background(), dir, config.DefaultConfig(), logger)
		if err != nil || client != nil {
			t.Fatalf("%s: StartGitHub = %v, %v; want nil, nil", remote, client, err)
		}
		if !strings.Contains(logs.String(), "delivery disabled: remote") || !strings.Contains(logs.String(), "is not on github.com") {
			t.Fatalf("%s: logs = %q, want the delivery disabled warning", remote, logs.String())
		}
		if strings.Contains(logs.String(), token) {
			t.Fatalf("logs show the token: %q", logs.String())
		}
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("gh ran for a remote not on github.com")
	}
}

func TestStartGitHubRemoteReadFailureIsAnError(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir, "https://github.com/o/r.git")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client, err := StartGitHub(ctx, dir, config.DefaultConfig(), quietLogger())
	if err == nil || client != nil {
		t.Fatalf("StartGitHub with a cancelled context = %v, %v; want an error", client, err)
	}
}

func TestStartGitHubPinsRepoAndChecks(t *testing.T) {
	log := fakeGHOnPath(t, passingGH)
	dir := t.TempDir()
	gitInit(t, dir, "git@github.com:angelocarasig/sandbox.git")

	client, err := StartGitHub(context.Background(), dir, config.DefaultConfig(), quietLogger())
	if err != nil || client == nil {
		t.Fatalf("StartGitHub = %v, %v", client, err)
	}
	if client.Repo != "angelocarasig/sandbox" || client.Remote != "origin" || client.Base != "main" {
		t.Fatalf("client = %+v", *client)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "repo view angelocarasig/sandbox --json viewerPermission") {
		t.Fatalf("gh calls = %q, want repo view pinned to the remote's repo", data)
	}
}

func TestStartGitHubFailures(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		arms   string
		check  github.StartupCheck
		fix    string
	}{
		{name: "not logged in", remote: "https://github.com/o/r.git", arms: `  "--version") echo "gh version 2.104.0" ;;
  "auth status "*) exit 1 ;;`, check: github.CheckAuth, fix: "gh auth login"},
		{name: "read-only", remote: "https://github.com/o/r.git", arms: `  "--version") echo "gh version 2.104.0" ;;
  "repo view "*) echo '{"viewerPermission":"READ"}' ;;`, check: github.CheckPermission, fix: "write access"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeGHOnPath(t, tt.arms)
			dir := t.TempDir()
			gitInit(t, dir, tt.remote)
			client, err := StartGitHub(context.Background(), dir, config.DefaultConfig(), quietLogger())
			var startupErr *github.StartupError
			if client != nil || !errors.As(err, &startupErr) || startupErr.Check != tt.check {
				t.Fatalf("StartGitHub = %v, %v; want a %s startup error", client, err, tt.check)
			}
			if !strings.Contains(err.Error(), tt.fix) {
				t.Fatalf("error %q lacks the fix %q", err, tt.fix)
			}
		})
	}
}
