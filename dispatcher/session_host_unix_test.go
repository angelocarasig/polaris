//go:build !windows

package dispatcher

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestSessionHostWaitsForItsAgentOnASignal: a SIGTERM to the host alone
// leaves it and its agent running; one to its process group stops the
// agent, and the host records that exit before it exits.
func TestSessionHostWaitsForItsAgentOnASignal(t *testing.T) {
	dir := t.TempDir()
	host := startTestHost(t, dir, "sh", "-c", echoAgent)
	// The host catches signals before it starts its agent: once the agent
	// answers, a signal finds the host ready.
	appendInput(t, dir, "ready\n")
	canonical := filepath.Join(dir, "canonical.ndjson")
	waitFor(t, "the agent to answer", func() bool { return len(fileLines(t, canonical)) == 1 })

	if err := syscall.Kill(host.identity.PID, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if !host.alive() {
		t.Fatal("the host died of a SIGTERM its agent did not get")
	}
	appendInput(t, dir, "still here\n")
	waitFor(t, "an answer after the signal", func() bool { return len(fileLines(t, canonical)) == 2 })

	if err := host.Terminate(); err != nil {
		t.Fatal(err)
	}
	if code := hostExitCode(t, dir); code != -1 {
		t.Fatalf("exit code = %d, want -1 for an agent ended by a signal", code)
	}
	select {
	case <-host.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the host outlived its agent")
	}
}
