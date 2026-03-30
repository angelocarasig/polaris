package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureWorktreesIgnored(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		existing *string // nil means the file does not exist
		want     string
	}{
		{"missing file", nil, "worktrees/\n"},
		{"empty file", ptr(""), "worktrees/\n"},
		{"other rules", ptr("state/\n"), "state/\nworktrees/\n"},
		{"no trailing newline", ptr("state/"), "state/\nworktrees/\n"},
		{"already present", ptr("state/\nworktrees/\n"), "state/\nworktrees/\n"},
		{"present without slash", ptr("worktrees\n"), "worktrees\n"},
		{"present anchored", ptr("/worktrees/\n"), "/worktrees/\n"},
		{"present with whitespace", ptr("  worktrees/  \n"), "  worktrees/  \n"},
		{"similar name is not a match", ptr("old-worktrees/\n"), "old-worktrees/\nworktrees/\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), ".polaris", ".gitignore")
			if tc.existing != nil {
				writeFile(t, path, *tc.existing)
			}

			if err := ensureWorktreesIgnored(path); err != nil {
				t.Fatalf("ensureWorktreesIgnored: %v", err)
			}
			if got := readString(t, path); got != tc.want {
				t.Fatalf("content = %q, want %q", got, tc.want)
			}

			// A second call converges: nothing changes.
			if err := ensureWorktreesIgnored(path); err != nil {
				t.Fatalf("second ensureWorktreesIgnored: %v", err)
			}
			if got := readString(t, path); got != tc.want {
				t.Fatalf("content after second call = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEnsureWorktreesIgnoredReadError(t *testing.T) {
	t.Parallel()
	// A directory at the gitignore path cannot be read as a file.
	path := filepath.Join(t.TempDir(), ".gitignore")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureWorktreesIgnored(path); err == nil {
		t.Fatal("expected an error when the gitignore path is a directory")
	}
}

func TestCreateIgnoresWorktreesViaPolarisGitignore(t *testing.T) {
	t.Parallel()
	skipWorktreeIntegrationShort(t)

	dir := setupTestRepo(t)
	// Commit the scaffolded .polaris/.gitignore so a clean tree stays clean.
	writeFile(t, filepath.Join(dir, ".polaris", ".gitignore"), "state/\n")
	runGitIn(t, dir, "add", ".polaris/.gitignore")
	runGitIn(t, dir, "commit", "-q", "-m", "scaffold .polaris")

	app := &App{Root: dir, Quiet: true}
	if err := app.Create("ignored-feat"); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	if got, want := readString(t, filepath.Join(dir, ".polaris", ".gitignore")), "state/\nworktrees/\n"; got != want {
		t.Errorf(".polaris/.gitignore = %q, want %q", got, want)
	}
	// The root .gitignore is never auto-edited.
	if fileExists(filepath.Join(dir, ".gitignore")) {
		t.Error("root .gitignore was created")
	}
	// Only the gitignore rule shows up; the live worktree does not.
	status := gitOutputIn(t, dir, "status", "--porcelain", "--untracked-files=all")
	if strings.TrimSpace(status) != "M .polaris/.gitignore" {
		t.Errorf("git status = %q, want only the .polaris/.gitignore edit", status)
	}
}

func ptr(s string) *string { return &s }

func readString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
