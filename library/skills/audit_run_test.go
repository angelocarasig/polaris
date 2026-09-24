package skills_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// runEnv is a repository with one change after base, a fake polaris whose
// proof config names the [enforce] format and lint commands, and a TMPDIR
// of its own, so a test can see what run.sh leaves behind.
type runEnv struct {
	repo, base, polaris, tmp string
}

func newRunEnv(t *testing.T, changed string) runEnv {
	t.Helper()
	e := runEnv{repo: auditRepo(t), tmp: t.TempDir(), polaris: filepath.Join(t.TempDir(), "polaris")}
	writeFile(t, e.polaris, "case \"$1 $2\" in\n'proof config') printf '%s\\n' \"$PROOF_JSON\" ;;\n'enforce '*) exit 0 ;;\nesac\n")
	if err := os.Chmod(e.polaris, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.repo, "README.txt"), "app\n")
	runGit(t, e.repo, "add", ".")
	runGit(t, e.repo, "commit", "-q", "-m", "base")
	e.base = runGit(t, e.repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(e.repo, changed), "let scale = 2.0\n")
	runGit(t, e.repo, "add", ".")
	runGit(t, e.repo, "commit", "-q", "-m", "feat: zoom")
	return e
}

func (e runEnv) cmd(t *testing.T, format, lint string, env ...string) *exec.Cmd {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("audit", "scripts", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	quote := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) }
	config := `{"enforce":{"format":"` + quote(format) + `","format_glob":"*.swift","lint":"` + quote(lint) + `","lint_glob":"*.swift"}}`
	cmd := exec.Command("sh", path, e.base)
	cmd.Dir = e.repo
	cmd.Env = append(os.Environ(), append([]string{"POLARIS_BIN=" + e.polaris, "PROOF_JSON=" + config, "TMPDIR=" + e.tmp}, env...)...)
	return cmd
}

func (e runEnv) run(t *testing.T, format, lint string, env ...string) (string, string, int) {
	t.Helper()
	cmd := e.cmd(t, format, lint, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), exitCode(err)
}

// assertClean fails when run.sh left a file in its TMPDIR or a worktree
// registered in the repository.
func (e runEnv) assertClean(t *testing.T) {
	t.Helper()
	if entries, err := os.ReadDir(e.tmp); err != nil || len(entries) != 0 {
		t.Fatalf("run.sh left %d entries in its TMPDIR (%v)", len(entries), err)
	}
	if list := runGit(t, e.repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
		t.Fatalf("run.sh left a worktree registered:\n%s", list)
	}
}

// TestAuditRunFailingFormatterIsAFinding reports a format command that
// fails, rather than calling the change formatted.
func TestAuditRunFailingFormatterIsAFinding(t *testing.T) {
	e := newRunEnv(t, "Zoom.swift")
	out, stderr, code := e.run(t, "echo 'swiftformat: parse error' >&2; exit 3", "")
	if code != 1 || !strings.Contains(out, "format command failed (exit 3)") || !strings.Contains(out, "swiftformat: parse error") {
		t.Fatalf("run.sh = exit %d\n%s\n%s\nwant the failed format command as a finding", code, out, stderr)
	}
	e.assertClean(t)
}

// TestAuditRunCleansUpOnExit removes its throwaway checkout and temporary
// directory however it ends: on an error after making them, and when it
// is terminated mid-check.
func TestAuditRunCleansUpOnExit(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		e := newRunEnv(t, "Zoom.swift")
		admin := filepath.Join(e.repo, ".git", "worktrees")
		if err := os.MkdirAll(admin, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(admin, 0o755) })
		_, stderr, code := e.run(t, "true", "")
		if code != 2 || !strings.Contains(stderr, "temporary worktree") {
			t.Fatalf("run.sh = exit %d, %q; want exit 2 for the checkout it could not make", code, stderr)
		}
		e.assertClean(t)
	})
	t.Run("terminated", func(t *testing.T) {
		e := newRunEnv(t, "Zoom.swift")
		cmd := e.cmd(t, "sleep 2", "")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			entries, _ := os.ReadDir(e.tmp)
			if len(entries) > 0 && strings.Count(runGit(t, e.repo, "worktree", "list"), "\n") == 1 {
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatal("run.sh never made its checkout")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil {
			t.Fatal("run.sh exited 0 after SIGTERM")
		}
		e.assertClean(t)
	})
}

// TestAuditRunPassesFileNamesWhole hands the format and lint commands each
// changed file as one argument, however odd its name: no word splitting,
// glob expansion or shell syntax.
func TestAuditRunPassesFileNamesWhole(t *testing.T) {
	name := `a b'c&d|e\f*$(x).swift`
	e := newRunEnv(t, name)
	writeFile(t, filepath.Join(e.repo, "Other.swift"), "let x = 1\n")
	log := filepath.Join(t.TempDir(), "args.log")
	args := filepath.Join(t.TempDir(), "args.sh")
	writeFile(t, args, "for f; do printf '%s\\n' \"$f\" >>\"$ARGS_LOG\"; done\n")
	out, stderr, code := e.run(t, "sh "+args+" {files}", "sh "+args+" {files}", "ARGS_LOG="+log)
	if code != 0 {
		t.Fatalf("run.sh = exit %d\n%s\n%s", code, out, stderr)
	}
	got, err := os.ReadFile(log)
	if err != nil || string(got) != name+"\n"+name+"\n" {
		t.Fatalf("format and lint got %q, %v; want %q once each", got, err, name)
	}
	e.assertClean(t)
}

// TestAuditJudgesHEADAndNewFiles checks what the change is: the commits
// from base to HEAD, plus new files not yet committed (untracked or only
// staged). An uncommitted edit of a tracked file is not judged, as the
// format and lint checks see HEAD.
func TestAuditJudgesHEADAndNewFiles(t *testing.T) {
	e := newRunEnv(t, "Zoom.swift")
	writeFile(t, filepath.Join(e.repo, "Zoom.swift"), "let scale = 2.0\nprint(scale)\n")
	writeFile(t, filepath.Join(e.repo, "Debug.swift"), "dump(scale)\n")
	writeFile(t, filepath.Join(e.repo, "Staged.swift"), "print(1)\n")
	writeFile(t, filepath.Join(e.repo, "NOTES.md"), "scratch\n")
	runGit(t, e.repo, "add", "Staged.swift", "NOTES.md")
	if out, code := runAudit(t, e.repo, "hygiene.sh", e.base); code != 1 ||
		out != "Debug.swift:1: debug print: dump(scale)\nStaged.swift:1: debug print: print(1)\n" {
		t.Fatalf("hygiene.sh = %q, exit %d; want the new files' prints, not the uncommitted edit's", out, code)
	}
	if out, code := runAudit(t, e.repo, "markdown.sh", e.base); code != 1 || out != "NOTES.md: new markdown file\n" {
		t.Fatalf("markdown.sh = %q, exit %d; want the staged markdown file", out, code)
	}
}
