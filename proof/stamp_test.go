package proof

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo returns a git repo with one commit holding tracked.txt.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, "tracked.txt"), "v1")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func TestStampCleanTree(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	sha, dirty, err := Stamp(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := runGit(t, dir, "rev-parse", "HEAD"); sha != want {
		t.Fatalf("sha = %q, want %q", sha, want)
	}
	if dirty {
		t.Fatal("clean tree reported dirty")
	}
}

func TestStampDirtyTree(t *testing.T) {
	t.Parallel()
	cases := map[string]func(dir string){
		"modified tracked": func(dir string) { writeFile(t, filepath.Join(dir, "tracked.txt"), "v2") },
		"untracked source": func(dir string) { writeFile(t, filepath.Join(dir, "src", "new.go"), "package x") },
		"staged":           func(dir string) { writeFile(t, filepath.Join(dir, "s.txt"), "s"); runGit(t, dir, "add", "s.txt") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := newRepo(t)
			mutate(dir)
			_, dirty, err := Stamp(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if !dirty {
				t.Fatal("dirty tree reported clean")
			}
		})
	}
}

func TestStampIgnoresProofInputs(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	shot := writeFile(t, filepath.Join(dir, "out", "demo.png"), "png")
	meta := writeFile(t, filepath.Join(dir, "meta.json"), "{}")

	_, dirty, err := Stamp(context.Background(), dir, shot, meta)
	if err != nil {
		t.Fatal(err)
	}
	if dirty {
		t.Fatal("tree with only the proof inputs untracked reported dirty")
	}

	writeFile(t, filepath.Join(dir, "other.txt"), "x")
	if _, dirty, _ := Stamp(context.Background(), dir, shot, meta); !dirty {
		t.Fatal("unrelated untracked file not reported dirty")
	}
}

func TestStampRenamedFileIsDirty(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	runGit(t, dir, "mv", "tracked.txt", "renamed.txt")
	// Ignoring the old path must not hide the rename.
	_, dirty, err := Stamp(context.Background(), dir, filepath.Join(dir, "tracked.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !dirty {
		t.Fatal("rename reported clean")
	}
}

func TestStampNotARepo(t *testing.T) {
	t.Parallel()
	if _, _, err := Stamp(context.Background(), t.TempDir()); err == nil {
		t.Fatal("Stamp outside a repo: no error")
	}
}

func TestStatusPathsSkipsRenameSource(t *testing.T) {
	t.Parallel()
	got := statusPaths("R  new.txt\x00old.txt\x00?? a b.png\x00 M x\x00")
	want := []string{"new.txt", "a b.png", "x"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("statusPaths = %q, want %q", got, want)
	}
}
