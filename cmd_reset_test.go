package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/internal/paths"
)

func chdirForTest(t *testing.T, dir string) {
	t.Helper()
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalDir) })
}

func TestResetRemovesRuntimeState(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State

	// Scaffold some files and subdirectories.
	for _, name := range []string{"orders.json", "mise.json", "polaris.lock"} {
		path := filepath.Join(runtimeDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	sessDir := filepath.Join(runtimeDir, "sessions")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "s1.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}

	chdirForTest(t, projectDir)

	app := &App{projectDir: projectDir}
	if err := runReset(app); err != nil {
		t.Fatalf("runReset: %v", err)
	}

	// .polaris/state/ should exist but be empty.
	entries, err := os.ReadDir(runtimeDir)
	if err != nil {
		t.Fatalf(".polaris/state directory should still exist: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf(".polaris/state should be empty, got %d entries", len(entries))
	}
}

func TestResetLeavesNonStatePolarisFilesUntouched(t *testing.T) {
	projectDir := t.TempDir()
	layout := paths.New(projectDir)

	keep := map[string]string{
		layout.Config: "mode = \"supervised\"\n",
		filepath.Join(layout.Skills, "custom", "SKILL.md"): "---\nname: custom\n---\n",
	}
	for path, content := range keep {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	if err := os.MkdirAll(layout.State, 0o755); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(layout.State, "orders.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	chdirForTest(t, projectDir)

	if err := runReset(&App{projectDir: projectDir}); err != nil {
		t.Fatalf("runReset: %v", err)
	}

	for path, want := range keep {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s removed by reset: %v", path, err)
		}
		if string(got) != want {
			t.Errorf("%s content = %q, want %q", path, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(layout.State, "orders.json")); !os.IsNotExist(err) {
		t.Errorf("state/orders.json should be removed, stat err = %v", err)
	}
}

func TestResetRefusesWhileStateLockHeld(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	lock, err := lockfile.TryLock(filepath.Join(runtimeDir, "polaris.lock"))
	if err != nil {
		t.Fatalf("take lock: %v", err)
	}
	t.Cleanup(func() { _ = lock.Close() })

	chdirForTest(t, projectDir)

	err = runReset(&App{projectDir: projectDir})
	if err == nil || !strings.Contains(err.Error(), "polaris is running") {
		t.Fatalf("runReset error = %v, want polaris is running", err)
	}
}

func TestResetToleratesMissingDir(t *testing.T) {
	projectDir := t.TempDir()
	// Don't create .polaris/ at all.

	chdirForTest(t, projectDir)

	app := &App{projectDir: projectDir}
	if err := runReset(app); err != nil {
		t.Fatalf("runReset should not error when .polaris does not exist: %v", err)
	}

	// Should create the empty state directory.
	if _, err := os.Stat(paths.New(projectDir).State); err != nil {
		t.Errorf(".polaris/state should exist after reset: %v", err)
	}
}
