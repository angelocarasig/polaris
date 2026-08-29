package loop

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/procx"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/shellx"
	"github.com/angelocarasig/polaris/internal/state"
)

// startSessionProcess starts a real process as session sessionID of an
// earlier loop: it records the process's identity in the session's
// process.json, as the dispatcher does. ignoreTerm makes it ignore SIGTERM.
// The returned channel closes once the process has exited and been reaped.
func startSessionProcess(t *testing.T, runtimeDir, sessionID string, ignoreTerm bool) <-chan struct{} {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("signals a POSIX process")
	}
	script := "echo ready; exec sleep 60"
	if ignoreTerm {
		script = "trap '' TERM; echo ready; exec sleep 60"
	}
	cmd := exec.Command("sh", "-c", script)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait until the shell has set its trap: a signal before then would
	// end it whatever the test wants.
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatalf("session process never became ready: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		err := cmd.Wait()
		t.Logf("session %s process exited: %v", sessionID, err)
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	id, err := procx.Identify(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(id)
	if err := os.WriteFile(filepath.Join(dir, "process.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return exited
}

func waitExit(t *testing.T, exited <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s is still running", what)
	}
}

// TestAgentSessionNameKeepsItsAttemptSuffix makes a name that the
// runtime's 48-character sanitize leaves whole, however long the order and
// agent IDs, so a launch is always found by its attempt. Agents whose IDs
// share a long prefix still get different names.
func TestAgentSessionNameKeepsItsAttemptSuffix(t *testing.T) {
	longOrder := "ENG-" + strings.Repeat("9", 40)
	longAgent := strings.Repeat("chronicler-", 6) + "1"
	agent := state.AgentNode{ID: longAgent, Attempts: make([]state.AttemptNode, 12)}
	name := agentSessionName(longOrder, agent)
	if got := shellx.SanitizeToken(name, "cook"); got != name {
		t.Fatalf("sanitize changes %q to %q", name, got)
	}
	if !strings.HasSuffix(name, "-a12") {
		t.Fatalf("name %q lost its attempt suffix", name)
	}
	other := state.AgentNode{ID: strings.Repeat("chronicler-", 6) + "2", Attempts: make([]state.AttemptNode, 12)}
	if agentSessionName(longOrder, other) == name {
		t.Fatalf("agents %q and %q share session name %q", longAgent, other.ID, name)
	}
	if agentSessionName(longOrder, agent) != name {
		t.Fatal("session name is not stable")
	}
}

// TestLaunchCutShortByACrashIsStoppedBeforeTheRetry covers a crash between
// starting an agent's session and recording agent_started: canonical state
// still shows the agent queued. After the restart the loop finds the
// session by its name, stops it, and only then starts the agent again.
func TestLaunchCutShortByACrashIsStoppedBeforeTheRetry(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	agent := env.agent(t, "a")
	orphanID := shellx.SanitizeToken(agentSessionName("42", agent), "cook") + "-20261201-090000-abc123"
	exited := startSessionProcess(t, env.loop.runtimeDir, orphanID, false)

	restarted := newOrderWorktreeEnvAt(t, env.loop.projectDir)
	if err := restarted.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	restarted.cycle(t)
	waitExit(t, exited, "the session launched before the crash")

	restarted.cycle(t)
	got := restarted.agent(t, "a")
	if got.Status != state.AgentRunning || got.SessionID == orphanID {
		t.Fatalf("agent = %q on %q, want running on a new session", got.Status, got.SessionID)
	}
}

// TestOrphanThatIgnoresStopIsKilled kills, through its recorded identity,
// an earlier loop's agent session that is still running agentStopGrace
// after the restart asked it to stop.
func TestOrphanThatIgnoresStopIsKilled(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.cycle(t)
	sessionID := env.agent(t, "a").SessionID
	exited := startSessionProcess(t, env.loop.runtimeDir, sessionID, true)

	restarted := newOrderWorktreeEnvAt(t, env.loop.projectDir)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	restarted.loop.deps.Now = func() time.Time { return now }
	if err := restarted.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	restarted.cycle(t)
	select {
	case <-exited:
		t.Fatal("the orphan exited on SIGTERM, which it ignores; the test proves nothing")
	case <-time.After(300 * time.Millisecond):
	}

	now = now.Add(agentStopGrace)
	restarted.cycle(t)
	waitExit(t, exited, "the orphan, past the grace period")
}

// TestRetiredSessionThatIgnoresStopIsKilled force-kills a stopped agent's
// session still running agentStopGrace after it was asked to stop.
func TestRetiredSessionThatIgnoresStopIsKilled(t *testing.T) {
	env := newAgentEnv(t)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	env.loop.deps.Now = func() time.Time { return now }
	env.spawn(t, "a", "sub")
	env.cycle(t)
	_, session := env.agentCall(t, "a")
	if err := env.loop.emitOrderEvent(ingest.EventAgentStopped, reducer.AgentEventPayload{OrderID: "42", AgentID: "a"}); err != nil {
		t.Fatal(err)
	}
	env.cycle(t)
	if session.status != "terminated" {
		t.Fatalf("session %q, want terminated", session.status)
	}
	now = now.Add(agentStopGrace)
	env.cycle(t)
	if session.status != "killed" {
		t.Fatalf("session %q, want killed past the grace period", session.status)
	}
}
