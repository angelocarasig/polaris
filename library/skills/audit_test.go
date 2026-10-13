package skills_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// auditRepo is a git repository with an identity of its own, for the
// audit scripts to diff.
func auditRepo(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the audit scripts are POSIX shell")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "config", "user.email", "t@example.com")
	runGit(t, dir, "config", "user.name", "t")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

// commitTree replaces the repository's files with the tree at src and
// commits it, returning the commit.
func commitTree(t *testing.T, repo, src, message string) string {
	t.Helper()
	entries, err := os.ReadDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != ".git" {
			if err := os.RemoveAll(filepath.Join(repo, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyTree(t, src, repo)
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", message)
	return runGit(t, repo, "rev-parse", "HEAD")
}

// copyTree copies the files under src into dst, over what is there.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// runAudit runs an audit script in repo against base and returns its
// output and exit code.
func runAudit(t *testing.T, repo, script, base string, env ...string) (string, int) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("audit", "scripts", script))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", path, base)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), 0
	case errors.As(err, &exit):
		if exit.ExitCode() == 2 {
			t.Fatalf("%s: %s", script, stderr.String())
		}
		return stdout.String(), exit.ExitCode()
	}
	t.Fatalf("%s: %v", script, err)
	return "", 0
}

// TestAuditBaseThatIsNeitherCommitNorTree names what the base may be: a
// commit, or a tree such as the empty tree the dashboard counts from.
func TestAuditBaseThatIsNeitherCommitNorTree(t *testing.T) {
	repo := auditRepo(t)
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	path, err := filepath.Abs(filepath.Join("audit", "scripts", "comments.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", path, "nope")
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "nope is not a commit or tree") {
		t.Fatalf("comments.sh nope: %v, %q; want exit 2 saying it is not a commit or tree", err, out)
	}
}

// TestAuditCommentsFixtures runs comments.sh on each case in
// audit/testdata/comments: the change from base/ to head/, both
// committed, plus a case's worktree/ files left uncommitted, must report
// exactly want.txt. A Swift file whose only comments are its header
// passes; an inline comment fails, as do comments in Go, shell and
// TypeScript, but not // inside a string (even one spanning lines), a
// shebang or a build directive. The audit judges HEAD: an uncommitted edit
// of a tracked file is not judged, but an untracked new file is.
func TestAuditCommentsFixtures(t *testing.T) {
	cases, err := os.ReadDir(filepath.Join("audit", "testdata", "comments"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name(), func(t *testing.T) {
			dir := filepath.Join("audit", "testdata", "comments", c.Name())
			repo := auditRepo(t)
			base := commitTree(t, repo, filepath.Join(dir, "base"), "base")
			commitTree(t, repo, filepath.Join(dir, "head"), "head")
			if _, err := os.Stat(filepath.Join(dir, "worktree")); err == nil {
				copyTree(t, filepath.Join(dir, "worktree"), repo)
			}
			want, err := os.ReadFile(filepath.Join(dir, "want.txt"))
			if err != nil {
				t.Fatal(err)
			}
			out, code := runAudit(t, repo, "comments.sh", base)
			if out != string(want) {
				t.Fatalf("comments.sh output:\n%s\nwant:\n%s", out, want)
			}
			if wantCode := map[bool]int{true: 0, false: 1}[len(want) == 0]; code != wantCode {
				t.Fatalf("exit %d, want %d", code, wantCode)
			}
		})
	}
}

// TestAuditMarkdownListsNewFiles lists each markdown file the change adds,
// committed or left untracked, and not one it only edits.
func TestAuditMarkdownListsNewFiles(t *testing.T) {
	repo := auditRepo(t)
	writeFile(t, filepath.Join(repo, "README.md"), "# app\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base := runGit(t, repo, "rev-parse", "HEAD")

	if out, code := runAudit(t, repo, "markdown.sh", base); code != 0 || out != "" {
		t.Fatalf("no change: %q, exit %d", out, code)
	}
	writeFile(t, filepath.Join(repo, "README.md"), "# app\n\nmore\n")
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "docs", "zoom.md"), "# zoom\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "docs")
	writeFile(t, filepath.Join(repo, "NOTES.md"), "scratch\n")

	out, code := runAudit(t, repo, "markdown.sh", base)
	if want := "NOTES.md: new markdown file\ndocs/zoom.md: new markdown file\n"; code != 1 || out != want {
		t.Fatalf("markdown.sh = %q, exit %d; want %q", out, code, want)
	}
}

// TestAuditRunCollectsEveryCheck runs run.sh with a fake polaris: it
// prints the Mechanical checks section with each check's command and its
// findings or "clean", runs [enforce] format and lint on the changed files
// in a throwaway worktree at HEAD (an unformatted file is a finding), and
// leaves the repository as it was.
func TestAuditRunCollectsEveryCheck(t *testing.T) {
	tools := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(tools, name)
		writeFile(t, path, content)
		return path
	}
	format := write("fmt.sh", "for f; do printf 'formatted\\n' >> \"$f\"; done\n")
	lint := write("lint.sh", "for f; do echo \"lint: $f has a warning\"; done; exit 1\n")
	polaris := write("polaris", "case \"$1 $2\" in\n"+
		"'proof config') printf '%s\\n' \"$PROOF_JSON\" ;;\n"+
		"'enforce commits') exit 0 ;;\n"+
		"'enforce ratchet') echo 'asyncAfter: 1 -> 1'; exit 0 ;;\n"+
		"*) exit 3 ;;\nesac\n")
	if err := os.Chmod(polaris, 0o755); err != nil {
		t.Fatal(err)
	}

	repo := auditRepo(t)
	writeFile(t, filepath.Join(repo, "README.txt"), "app\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base := runGit(t, repo, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(repo, "App"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "App", "Zoom.swift"), "let scale = 2.0 // pinch\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "zoom")

	run := func(formatCmd, lintCmd string) (string, int) {
		t.Helper()
		config := `{"enforce":{"format":"` + formatCmd + `","format_glob":"*.swift","lint":"` + lintCmd + `","lint_glob":""}}`
		return runAudit(t, repo, "run.sh", base, "POLARIS_BIN="+polaris, "PROOF_JSON="+config)
	}
	out, code := run("sh "+format+" {files}", "sh "+lint+" {files}")
	for _, want := range []string{
		"## Mechanical checks", "### No comments", "App/Zoom.swift:1: let scale = 2.0 // pinch",
		"### New markdown\n\n`markdown.sh " + base + "`: clean", "### Commits\n\n`polaris enforce commits --base " + base + "`: clean",
		"### Ratchet", "### format", "not formatted: App/Zoom.swift", "### lint", "lint: App/Zoom.swift has a warning",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("run.sh output lacks %q:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1 for the findings", code)
	}
	if status := runGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("run.sh left changes in the repository: %q", status)
	}
	if list := runGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
		t.Fatalf("run.sh left a worktree behind:\n%s", list)
	}

	out, _ = run("", "")
	if !strings.Contains(out, "No `[enforce] format` command is configured.") {
		t.Fatalf("run.sh without [enforce] commands:\n%s", out)
	}
}

// TestAuditRunFallsBackToTheOrderBase runs run.sh with no base: it uses
// the order's recorded base commit from polaris proof config, and refuses
// when there is none.
func TestAuditRunFallsBackToTheOrderBase(t *testing.T) {
	polaris := filepath.Join(t.TempDir(), "polaris")
	writeFile(t, polaris, "case \"$1 $2\" in\n'proof config') printf '%s\\n' \"$PROOF_JSON\" ;;\n'enforce '*) exit 0 ;;\nesac\n")
	if err := os.Chmod(polaris, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := auditRepo(t)
	writeFile(t, filepath.Join(repo, "README.txt"), "app\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "feat: nothing")

	run := func(config string) (string, string, error) {
		path, err := filepath.Abs(filepath.Join("audit", "scripts", "run.sh"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", path)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "POLARIS_BIN="+polaris, "PROOF_JSON="+config)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err = cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	out, stderr, err := run(`{"order_base":"` + base + `","enforce":{}}`)
	if err != nil || !strings.Contains(out, "Base "+base[:7]) {
		t.Fatalf("run.sh with no base = %v, %q\n%s; want the order's base %s used", err, stderr, out, base)
	}
	if _, stderr, err := run(`{"order_base":null,"enforce":{}}`); err == nil || !strings.Contains(stderr, "no base") {
		t.Fatalf("run.sh with no base anywhere = %v, %q; want a refusal", err, stderr)
	}
}

// TestAuditHygieneFindsDebugAndMarkers lists debug prints, TEMP-style
// markers, and changed dependency and schema files, and nothing else.
func TestAuditHygieneFindsDebugAndMarkers(t *testing.T) {
	repo := auditRepo(t)
	writeFile(t, filepath.Join(repo, "go.mod"), "module app\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base := runGit(t, repo, "rev-parse", "HEAD")

	if err := os.MkdirAll(filepath.Join(repo, "App", "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "go.mod"), "module app\n\nrequire example.com/x v1.0.0\n")
	writeFile(t, filepath.Join(repo, "App", "Zoom.swift"), "let scale = 2.0\nprint(scale)\nlet temp = model.print(1)\nlet TEMP = 3\n")
	writeFile(t, filepath.Join(repo, "App", "zoom.ts"), "console.log(scale);\nconst logger = makeLogger();\n")
	writeFile(t, filepath.Join(repo, "App", "migrations", "002.sql"), "alter table pages add zoom real;\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "zoom")

	out, code := runAudit(t, repo, "hygiene.sh", base)
	want := []string{
		"App/Zoom.swift:2: debug print: print(scale)",
		"App/Zoom.swift:4: temporary marker: let TEMP = 3",
		"App/migrations/002.sql: schema changed",
		"App/zoom.ts:1: debug print: console.log(scale);",
		"go.mod: dependencies changed",
	}
	if code != 1 || out != strings.Join(want, "\n")+"\n" {
		t.Fatalf("hygiene.sh = %q, exit %d; want\n%s", out, code, strings.Join(want, "\n"))
	}
}
