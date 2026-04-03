package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/internal/migrate"
)

func gitStatusIgnored(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--ignored").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, out)
	}
	return string(out)
}

func TestRunMigratePlanModeChangesNothing(t *testing.T) {
	dir := legacyProject(t)
	before := gitStatusIgnored(t, dir)

	var out bytes.Buffer
	if err := runMigrate(&out, dir, false); err != nil {
		t.Fatalf("runMigrate: %v", err)
	}
	for _, want := range []string{"Migration plan for", ".polaris.toml -> .polaris/config.toml", "Dry run: nothing was changed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
	if after := gitStatusIgnored(t, dir); after != before {
		t.Fatalf("plan mode changed the project:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, ".polaris")); err == nil {
		t.Fatal("plan mode created .polaris/")
	}
}

func TestRunMigrateApplyRefusesHeldInstanceLock(t *testing.T) {
	dir := legacyProject(t)
	path := filepath.Join(dir, filepath.FromSlash(migrate.InstanceLockRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	other, err := lockfile.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	var out bytes.Buffer
	if err := runMigrate(&out, dir, true); !errors.Is(err, migrate.ErrLockHeld) {
		t.Fatalf("runMigrate --apply err = %v, want ErrLockHeld\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".polaris.toml")); err != nil {
		t.Fatalf(".polaris.toml touched while the lock was held: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".polaris", "config.toml")); err == nil {
		t.Fatal("apply wrote .polaris/config.toml while the lock was held")
	}
}

func TestRunMigrateApplyThenNothingToDo(t *testing.T) {
	dir := legacyProject(t)

	var out bytes.Buffer
	if err := runMigrate(&out, dir, true); err != nil {
		t.Fatalf("runMigrate --apply: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Migrated") {
		t.Fatalf("apply output missing summary:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".polaris", "config.toml")); err != nil {
		t.Fatalf(".polaris/config.toml not created: %v", err)
	}

	// Apply released the instance lock.
	lock, err := lockfile.TryLock(filepath.Join(dir, filepath.FromSlash(migrate.InstanceLockRel)))
	if err != nil {
		t.Fatalf("instance lock still held after apply: %v", err)
	}
	_ = lock.Close()

	out.Reset()
	if err := runMigrate(&out, dir, true); err != nil {
		t.Fatalf("second runMigrate --apply: %v", err)
	}
	if !strings.Contains(out.String(), "Nothing to migrate") {
		t.Fatalf("second run did something:\n%s", out.String())
	}

	// The migrated project passes the legacy gate.
	if err := checkLegacyLayout("start", dir); err != nil {
		t.Fatalf("legacy gate after migrate: %v", err)
	}
}
