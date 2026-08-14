package monitor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/procx"
)

// TestMain lets a test start this binary as a long-lived process:
// MONITOR_TEST_SLEEP=1 makes it sleep instead of testing.
func TestMain(m *testing.M) {
	if os.Getenv("MONITOR_TEST_SLEEP") == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type sleeper struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

// startSleeper starts a process in a group of its own, so a wrong group
// signal reaches only it and never the test.
func startSleeper(t *testing.T) sleeper {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "MONITOR_TEST_SLEEP=1")
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleeper: %v", err)
	}
	s := sleeper{cmd: cmd, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-s.exited
	})
	return s
}

func (s sleeper) identity(t *testing.T) procx.Identity {
	t.Helper()
	id, err := procx.Identify(s.cmd.Process.Pid)
	if err != nil {
		t.Fatalf("identify sleeper: %v", err)
	}
	return id
}

func (s sleeper) requireRunning(t *testing.T) {
	t.Helper()
	select {
	case <-s.exited:
		t.Fatal("the process was signalled")
	case <-time.After(300 * time.Millisecond):
	}
}

func (s sleeper) requireExit(t *testing.T) {
	t.Helper()
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the process is still running")
	}
}

func writeIdentity(t *testing.T, runtimeDir, sessionID string, id procx.Identity) {
	t.Helper()
	dir := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "process.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// finishedMonitor is a monitor whose sessions all claim to have finished,
// with the real PID observer deciding whether each is still alive.
func finishedMonitor(runtimeDir string, sessionIDs ...string) *Monitor {
	m := NewMonitor(runtimeDir)
	claims := map[string]SessionClaims{}
	for _, id := range sessionIDs {
		claims[id] = SessionClaims{SessionID: id, Completed: true}
	}
	m.claims = stubClaimsReader{claims: claims}
	m.tickets = &stubTicketMaterializer{}
	return m
}

// TestRunOnceLeavesAProcessThatReusedASessionPID reproduces the live kill:
// a finished session's process.json names a PID that now belongs to an
// unrelated process. The monitor must not signal it, or its group.
func TestRunOnceLeavesAProcessThatReusedASessionPID(t *testing.T) {
	runtimeDir := t.TempDir()
	s := startSleeper(t)
	pid := s.cmd.Process.Pid
	writeIdentity(t, runtimeDir, "old-session", procx.Identity{PID: pid, PGID: pid, Start: "started-long-ago"})

	metas, err := finishedMonitor(runtimeDir, "old-session").RunOnce(context.Background(), []string{"old-session"})
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	s.requireRunning(t)
	if len(metas) != 1 || metas[0].Alive {
		t.Fatalf("metas = %+v, want the stale session not alive", metas)
	}

	TerminateSession(runtimeDir, "old-session")
	ForceKillSession(runtimeDir, "old-session")
	s.requireRunning(t)
}

// TestRunOnceRepairsOnlyTrackedSessions closes a finished session that is
// still running only when the loop tracks it as live.
func TestRunOnceRepairsOnlyTrackedSessions(t *testing.T) {
	runtimeDir := t.TempDir()
	s := startSleeper(t)
	writeIdentity(t, runtimeDir, "cook-a", s.identity(t))
	m := finishedMonitor(runtimeDir, "cook-a")

	if _, err := m.RunOnce(context.Background(), nil); err != nil {
		t.Fatalf("RunOnce untracked: %v", err)
	}
	s.requireRunning(t)

	if _, err := m.RunOnce(context.Background(), []string{"cook-a"}); err != nil {
		t.Fatalf("RunOnce tracked: %v", err)
	}
	s.requireExit(t)
}
