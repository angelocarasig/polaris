package monitor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLogObservationCountsToolHeartbeats keeps an agent inside a long tool
// call active: its canonical log is quiet, but the raw log gets Claude's
// tool_progress heartbeat every 30 seconds.
func TestLogObservationCountsToolHeartbeats(t *testing.T) {
	runtimeDir := t.TempDir()
	dir := filepath.Join(runtimeDir, "sessions", "profiler-1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(dir, "canonical.ndjson")
	raw := filepath.Join(dir, "raw.ndjson")
	for _, path := range []string{canonical, raw} {
		if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	quiet := time.Now().Add(-9 * time.Minute).Truncate(time.Second)
	heartbeat := time.Now().Add(-20 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(canonical, quiet, quiet); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(raw, heartbeat, heartbeat); err != nil {
		t.Fatal(err)
	}

	obs, err := canonicalLogObservation(runtimeDir, "profiler-1")
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if !obs.LogMTime.Equal(heartbeat.UTC()) {
		t.Fatalf("log mtime = %v, want the raw log's heartbeat %v", obs.LogMTime, heartbeat.UTC())
	}
}

func TestHeartbeatObserverAliveWhenFresh(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-a"
	sessionPath := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionPath, 0o755); err != nil {
		t.Fatalf("mkdir session path: %v", err)
	}

	now := time.Date(2026, time.February, 24, 6, 0, 0, 0, time.UTC)
	payload, err := json.Marshal(map[string]any{
		"timestamp":   now.Add(-10 * time.Second).Format(time.RFC3339Nano),
		"ttl_seconds": 30,
	})
	if err != nil {
		t.Fatalf("marshal heartbeat: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessionPath, "heartbeat.json"), payload, 0o644); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}

	observer := NewHeartbeatObserver(runtimeDir)
	observer.now = func() time.Time { return now }
	observation, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if !observation.Alive {
		t.Fatal("expected alive heartbeat")
	}
}

func TestHeartbeatObserverNotAliveWhenStale(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-a"
	sessionPath := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionPath, 0o755); err != nil {
		t.Fatalf("mkdir session path: %v", err)
	}

	now := time.Date(2026, time.February, 24, 6, 0, 0, 0, time.UTC)
	payload, err := json.Marshal(map[string]any{
		"timestamp":   now.Add(-61 * time.Second).Format(time.RFC3339Nano),
		"ttl_seconds": 30,
	})
	if err != nil {
		t.Fatalf("marshal heartbeat: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessionPath, "heartbeat.json"), payload, 0o644); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}

	observer := NewHeartbeatObserver(runtimeDir)
	observer.now = func() time.Time { return now }
	observation, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if observation.Alive {
		t.Fatal("expected stale heartbeat to be not alive")
	}
}

func TestHeartbeatObserverMissingHeartbeatIsNotAlive(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-a"
	sessionPath := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionPath, 0o755); err != nil {
		t.Fatalf("mkdir session path: %v", err)
	}

	observer := NewHeartbeatObserver(runtimeDir)
	observation, err := observer.Observe(sessionID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if observation.Alive {
		t.Fatal("expected missing heartbeat to be not alive")
	}
}

type countingObserver struct {
	calls []string
}

func (o *countingObserver) Observe(sessionID string) (Observation, error) {
	o.calls = append(o.calls, sessionID)
	return Observation{SessionID: sessionID}, nil
}

func TestCompositeObserverRoutesByRuntime(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionLocal := "cook-local"
	sessionRemote := "cook-remote"
	for _, sessionID := range []string{sessionLocal, sessionRemote} {
		if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions", sessionID), 0o755); err != nil {
			t.Fatalf("mkdir session path: %v", err)
		}
	}
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", sessionLocal, "spawn.json"),
		[]byte(`{"runtime":"process"}`),
		0o644,
	); err != nil {
		t.Fatalf("write local spawn: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(runtimeDir, "sessions", sessionRemote, "spawn.json"),
		[]byte(`{"runtime":"sprites"}`),
		0o644,
	); err != nil {
		t.Fatalf("write remote spawn: %v", err)
	}

	localObserver := &countingObserver{}
	remoteObserver := &countingObserver{}
	composite := NewCompositeObserver(runtimeDir, localObserver, remoteObserver)

	if _, err := composite.Observe(sessionLocal); err != nil {
		t.Fatalf("observe local: %v", err)
	}
	if _, err := composite.Observe(sessionRemote); err != nil {
		t.Fatalf("observe remote: %v", err)
	}

	if len(localObserver.calls) != 1 || localObserver.calls[0] != sessionLocal {
		t.Fatalf("local observer calls = %#v", localObserver.calls)
	}
	if len(remoteObserver.calls) != 1 || remoteObserver.calls[0] != sessionRemote {
		t.Fatalf("remote observer calls = %#v", remoteObserver.calls)
	}
}

func TestCompositeObserverReReadsRuntimeEachCall(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-remote"
	sessionPath := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionPath, 0o755); err != nil {
		t.Fatalf("mkdir session path: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessionPath, "spawn.json"), []byte(`{"runtime":"sprites"}`), 0o644); err != nil {
		t.Fatalf("write spawn: %v", err)
	}

	localObserver := &countingObserver{}
	remoteObserver := &countingObserver{}
	composite := NewCompositeObserver(runtimeDir, localObserver, remoteObserver)

	if _, err := composite.Observe(sessionID); err != nil {
		t.Fatalf("first observe: %v", err)
	}
	if len(remoteObserver.calls) != 1 {
		t.Fatalf("remote observer calls after first = %d, want 1", len(remoteObserver.calls))
	}

	// Rewrite spawn.json to change runtime — observer should pick it up.
	if err := os.WriteFile(filepath.Join(sessionPath, "spawn.json"), []byte(`{"runtime":"process"}`), 0o644); err != nil {
		t.Fatalf("rewrite spawn: %v", err)
	}
	if _, err := composite.Observe(sessionID); err != nil {
		t.Fatalf("second observe: %v", err)
	}

	if len(localObserver.calls) != 1 {
		t.Fatalf("local observer calls = %d, want 1", len(localObserver.calls))
	}
	if len(remoteObserver.calls) != 1 {
		t.Fatalf("remote observer calls = %d, want 1 (should not have increased)", len(remoteObserver.calls))
	}
}

func TestCompositeObserverDefaultsToLocalWhenSpawnMissing(t *testing.T) {
	runtimeDir := t.TempDir()
	sessionID := "cook-no-spawn"
	sessionPath := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(sessionPath, 0o755); err != nil {
		t.Fatalf("mkdir session path: %v", err)
	}

	localObserver := &countingObserver{}
	remoteObserver := &countingObserver{}
	composite := NewCompositeObserver(runtimeDir, localObserver, remoteObserver)

	// First observe without spawn.json — should use local.
	if _, err := composite.Observe(sessionID); err != nil {
		t.Fatalf("first observe: %v", err)
	}
	if len(localObserver.calls) != 1 {
		t.Fatalf("local observer calls = %d, want 1", len(localObserver.calls))
	}

	// Write spawn.json as sprites — should now use remote.
	if err := os.WriteFile(filepath.Join(sessionPath, "spawn.json"), []byte(`{"runtime":"sprites"}`), 0o644); err != nil {
		t.Fatalf("write spawn: %v", err)
	}
	if _, err := composite.Observe(sessionID); err != nil {
		t.Fatalf("second observe: %v", err)
	}
	if len(remoteObserver.calls) != 1 {
		t.Fatalf("remote observer calls = %d, want 1", len(remoteObserver.calls))
	}
}
