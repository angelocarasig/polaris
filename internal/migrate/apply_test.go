package migrate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readLinkOrFail(t *testing.T, link string) string {
	t.Helper()
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink %s: %v", link, err)
	}
	return got
}

func TestRelinkSwapsTarget(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "skills")
	if err := os.Symlink("../.agents/skills", link); err != nil {
		t.Fatal(err)
	}

	if err := relink(link, "../.polaris/skills"); err != nil {
		t.Fatalf("relink: %v", err)
	}
	if got := readLinkOrFail(t, link); got != "../.polaris/skills" {
		t.Fatalf("link target = %q, want ../.polaris/skills", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("relink left extra entries: %v", entries)
	}
}

// A target longer than any OS allows makes creating the new link fail after
// the directory has been found writable: removing the old link first would
// lose it here.
func TestRelinkBadTargetKeepsOldLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "skills")
	if err := os.Symlink("../.agents/skills", link); err != nil {
		t.Fatal(err)
	}

	if err := relink(link, strings.Repeat("x", 70000)); err == nil {
		t.Fatal("relink with an over-long target succeeded")
	}
	if got := readLinkOrFail(t, link); got != "../.agents/skills" {
		t.Fatalf("link target = %q after a failed relink, want the old ../.agents/skills", got)
	}
}

func TestRelinkReadOnlyDirKeepsOldLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block writes on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "skills")
	if err := os.Symlink("../.agents/skills", link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := relink(link, "../.polaris/skills"); err == nil {
		t.Fatal("relink in a read-only directory succeeded")
	}
	if got := readLinkOrFail(t, link); got != "../.agents/skills" {
		t.Fatalf("link target = %q after a failed relink, want the old ../.agents/skills", got)
	}
}
