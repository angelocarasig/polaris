package monitor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/procx"
)

func TestPidObserverAliveForCurrentProcess(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-pid-alive"
	sessionDir := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Write canonical log so observation has log stats.
	canonicalPath := filepath.Join(sessionDir, "canonical.ndjson")
	if err := os.WriteFile(canonicalPath, []byte("{\"type\":\"init\"}\n"), 0o644); err != nil {
		t.Fatalf("write canonical: %v", err)
	}

	// Write process.json identifying this process (known alive).
	id, err := procx.Identify(os.Getpid())
	if err != nil {
		t.Fatalf("identify: %v", err)
	}
	writeIdentity(t, runtimeDir, sessionID, id)

	observer := NewPidObserver(runtimeDir)
	obs, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if !obs.Alive {
		t.Fatal("expected alive for current process PID")
	}
	if obs.LogSize == 0 {
		t.Fatal("expected non-zero log size")
	}
}

func TestPidObserverDeadForBogusProcess(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-pid-dead"
	sessionDir := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// PID 2147483647 is almost certainly not running.
	meta, _ := json.Marshal(map[string]any{
		"pid":        2147483647,
		"session_id": sessionID,
		"started_at": time.Now().UTC().Format(time.RFC3339),
	})
	if err := os.WriteFile(filepath.Join(sessionDir, "process.json"), meta, 0o644); err != nil {
		t.Fatalf("write process.json: %v", err)
	}

	observer := NewPidObserver(runtimeDir)
	obs, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if obs.Alive {
		t.Fatal("expected dead for bogus PID")
	}
}

func TestPidObserverMissingProcessJsonFallsBack(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-no-process"
	sessionDir := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// No process.json — observer should return Alive=false without error.
	observer := NewPidObserver(runtimeDir)
	obs, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if obs.Alive {
		t.Fatal("expected not alive when process.json is missing")
	}
}

func TestSessionAliveReturnsTrue(t *testing.T) {
	runtimeDir := t.TempDir()
	id, err := procx.Identify(os.Getpid())
	if err != nil {
		t.Fatalf("identify: %v", err)
	}
	writeIdentity(t, runtimeDir, "cook-alive-check", id)

	if !SessionAlive(runtimeDir, "cook-alive-check") {
		t.Fatal("expected alive for current process")
	}
}

// A live PID with no recorded start time cannot be told apart from a later
// process that reused it, so it does not count as the session.
func TestSessionAliveNeedsTheStartTime(t *testing.T) {
	runtimeDir := t.TempDir()
	writeIdentity(t, runtimeDir, "cook-bare-pid", procx.Identity{PID: os.Getpid()})

	if SessionAlive(runtimeDir, "cook-bare-pid") {
		t.Fatal("expected not alive without a start time")
	}
}

func TestSessionAliveReturnsFalseOnMissing(t *testing.T) {
	runtimeDir := t.TempDir()
	if SessionAlive(runtimeDir, "nonexistent") {
		t.Fatal("expected false for missing session")
	}
}
