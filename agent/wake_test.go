package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWatchSnapshotWakesOnReplace wakes when the snapshot is replaced, as
// the loop writes it, and not for other files.
func TestWatchSnapshotWakesOnReplace(t *testing.T) {
	dir := t.TempDir()
	wake, stop, err := WatchSnapshot(dir)
	if err != nil {
		t.Fatalf("WatchSnapshot: %v", err)
	}
	defer stop()

	if err := os.WriteFile(filepath.Join(dir, "control.ndjson"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
		t.Fatal("woke for another file")
	case <-time.After(200 * time.Millisecond):
	}

	tmp := filepath.Join(dir, SnapshotFile+".tmp")
	if err := os.WriteFile(tmp, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, SnapshotFile)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	case <-time.After(5 * time.Second):
		t.Fatal("no wake after the snapshot was replaced")
	}
}
