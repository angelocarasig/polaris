package dispatcher

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/procx"
)

// spawnHostEnv makes the test binary start a session host and exit at
// once, printing the host's identity: the host's parent is then gone.
const spawnHostEnv = "POLARIS_TEST_SPAWN_HOST"

// TestMain lets the test binary stand in for polaris: as a session host,
// and as a parent that starts one and exits.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == SessionHostCommand {
		os.Exit(SessionHostMain(os.Args[2:]))
	}
	if dir := os.Getenv(spawnHostEnv); dir != "" {
		host, err := startHost(hostCommand(dir, "sh", "-c", echoAgent), filepath.Join(dir, hostLogFile))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(host.identity)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// echoAgent answers each input line with a result naming it, its last line
// even without a newline, and says goodbye on stderr when its input ends.
const echoAgent = `while IFS= read -r line || [ -n "$line" ]; do
  printf '{"type":"result","subtype":"success","result":"%s","total_cost_usd":0.01}\n' "$line"
done
echo bye >&2`

// fakeClaude is Claude Code's stream-json mode in miniature: an init, then
// a turn for each message it is sent, until its input ends.
const fakeClaude = `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"fake-claude"}'
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"turn %d"}]}}\n' "$n"
  echo '{"type":"result","subtype":"success","total_cost_usd":0.01}'
done
`

func hostCommand(dir string, argv ...string) *exec.Cmd {
	return exec.Command(os.Args[0], append([]string{SessionHostCommand, "--dir", dir, "--"}, argv...)...)
}

// startTestHost starts a session host for argv in dir and kills it, with
// its agent, when the test ends.
func startTestHost(t *testing.T, dir string, argv ...string) *hostProcess {
	t.Helper()
	host, err := startHost(hostCommand(dir, argv...), filepath.Join(dir, hostLogFile))
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	t.Cleanup(func() {
		_ = host.ForceKill()
		<-host.exited
	})
	return host
}

func appendInput(t *testing.T, dir, text string) {
	t.Helper()
	if _, err := (hostStdinWriter{path: filepath.Join(dir, hostStdinFile)}).Write([]byte(text)); err != nil {
		t.Fatalf("append input: %v", err)
	}
}

func finishInput(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, hostStdinEOFFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls until done holds, failing after a while.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fileLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func hostExitCode(t *testing.T, dir string) int {
	t.Helper()
	var code int
	waitFor(t, "exit.json", func() bool {
		var ok bool
		code, ok = readHostExit(dir)
		return ok
	})
	return code
}

// TestSessionHostForwardsInputAndStampsOutput: the host forwards whole
// input lines as they are appended, holds back a partial one until the
// input is marked finished, then closes the agent's stdin; it stamps the
// agent's output into raw.ndjson and canonical.ndjson, keeps its stderr
// and records its exit.
func TestSessionHostForwardsInputAndStampsOutput(t *testing.T) {
	dir := t.TempDir()
	appendInput(t, dir, "one\n")
	startTestHost(t, dir, "sh", "-c", echoAgent)

	canonical := filepath.Join(dir, "canonical.ndjson")
	waitFor(t, "the first answer", func() bool { return len(fileLines(t, canonical)) == 1 })
	appendInput(t, dir, "two\nthr")
	waitFor(t, "the second answer", func() bool { return len(fileLines(t, canonical)) == 2 })
	time.Sleep(4 * hostPollInterval)
	if got := fileLines(t, canonical); len(got) != 2 {
		t.Fatalf("canonical = %q; the partial line was forwarded before its newline", got)
	}
	appendInput(t, dir, "ee")
	finishInput(t, dir)

	if code := hostExitCode(t, dir); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	raw := fileLines(t, filepath.Join(dir, "raw.ndjson"))
	if len(raw) != 3 || !strings.Contains(raw[2], `"result":"three"`) || !strings.Contains(raw[0], `"_ts"`) {
		t.Fatalf("raw.ndjson = %q, want three stamped results, the last one three", raw)
	}
	if got := fileLines(t, canonical); len(got) != 3 || !strings.Contains(got[0], `"type":"result"`) {
		t.Fatalf("canonical.ndjson = %q, want three results", got)
	}
	if stderr := fileLines(t, filepath.Join(dir, "stderr.log")); len(stderr) != 1 || stderr[0] != "bye" {
		t.Fatalf("stderr.log = %q, want bye", stderr)
	}
}

// TestSessionHostRecordsTheAgentsExitCode: exit.json holds the agent's
// exit code, and 127 when it could not be started.
func TestSessionHostRecordsTheAgentsExitCode(t *testing.T) {
	dir := t.TempDir()
	startTestHost(t, dir, "sh", "-c", "exit 3")
	if code := hostExitCode(t, dir); code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}

	missing := t.TempDir()
	startTestHost(t, missing, filepath.Join(missing, "no-such-agent"))
	if code := hostExitCode(t, missing); code != hostStartFailedExitCode {
		t.Fatalf("exit code of an agent that cannot start = %d, want %d", code, hostStartFailedExitCode)
	}
}

// TestSessionHostOutlivesItsParent: a host whose parent exits keeps its
// agent running, still forwarding input and writing output, until the
// agent's input ends.
func TestSessionHostOutlivesItsParent(t *testing.T) {
	dir := t.TempDir()
	parent := exec.Command(os.Args[0], "-test.run=^$")
	parent.Env = append(os.Environ(), spawnHostEnv+"="+dir)
	out, err := parent.Output()
	if err != nil {
		t.Fatalf("parent: %v", err)
	}
	var id procx.Identity
	if err := json.Unmarshal(out, &id); err != nil {
		t.Fatalf("parent printed %q: %v", out, err)
	}
	t.Cleanup(id.ForceKill)

	time.Sleep(200 * time.Millisecond)
	if !id.Live() {
		t.Fatal("the host exited with its parent")
	}
	appendInput(t, dir, "after the parent\n")
	waitFor(t, "an answer after the parent exited", func() bool {
		lines := fileLines(t, filepath.Join(dir, "canonical.ndjson"))
		return len(lines) == 1 && lines[0] != ""
	})
	finishInput(t, dir)
	if code := hostExitCode(t, dir); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	waitFor(t, "the host to exit", func() bool { return !id.Live() })
}

// startTestDispatcher returns a dispatcher whose session hosts are the test
// binary and whose claude is fakeClaude.
func startTestDispatcher(t *testing.T, runtimeDir string) *ProcessDispatcher {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	return NewProcessDispatcher(ProcessDispatcherConfig{
		ProjectDir:      t.TempDir(),
		RuntimeDir:      runtimeDir,
		PolarisBin:      os.Args[0],
		RuntimeKind:     "process",
		ProviderConfigs: ProviderConfigs{Claude: ProviderConfig{Path: bin}},
	})
}

func countEvents(t *testing.T, runtimeDir, sessionID string, match func(event.Event) bool) int {
	t.Helper()
	path := filepath.Join(runtimeDir, "sessions", sessionID, "events.ndjson")
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var ev event.Event
		if json.Unmarshal(scanner.Bytes(), &ev) == nil && match(ev) {
			n++
		}
	}
	return n
}

func actionSays(text string) func(event.Event) bool {
	return func(ev event.Event) bool {
		return ev.Type == event.EventAction && strings.Contains(string(ev.Payload), text)
	}
}

// TestProcessSessionReattachPicksUpWhereItStopped: a detached session's
// agent runs on; a reattached session follows it from where the first
// stopped, with no event logged twice, steers it, and completes it.
func TestProcessSessionReattachPicksUpWhereItStopped(t *testing.T) {
	runtimeDir := t.TempDir()
	d := startTestDispatcher(t, runtimeDir)
	first, err := d.Dispatch(context.Background(), DispatchRequest{
		Name: "reattach", Prompt: "Do the thing", Provider: "claude", Model: "fake",
		WorktreePath: t.TempDir(), AllowPrimaryCheckout: true,
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	id := first.ID()
	sessionDir := filepath.Join(runtimeDir, "sessions", id)
	meta, err := readProcessMetadata(sessionDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(meta.Identity.ForceKill)
	waitFor(t, "turn 1", func() bool { return countEvents(t, runtimeDir, id, actionSays("turn 1")) == 1 })

	if !first.(*processSession).Detach() {
		t.Fatal("detach refused")
	}
	select {
	case <-first.Done():
		t.Fatal("a detached session is done")
	default:
	}
	if !meta.Identity.Live() {
		t.Fatal("detaching stopped the session host")
	}

	second, err := startTestDispatcher(t, runtimeDir).Reattach(context.Background(), id)
	if err != nil {
		t.Fatalf("reattach: %v", err)
	}
	if got := second.TotalCost(); got != 0.01 {
		t.Fatalf("reattached cost = %v, want the first turn's 0.01", got)
	}
	if second.Controller().Idle() != true {
		t.Fatal("reattached controller is busy; the first turn ended")
	}
	if err := second.Controller().SendMessage(context.Background(), "Go on"); err != nil {
		t.Fatalf("steer: %v", err)
	}
	waitFor(t, "turn 2", func() bool { return countEvents(t, runtimeDir, id, actionSays("turn 2")) == 1 })
	if err := second.Terminate(); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	select {
	case <-second.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the reattached session did not end")
	}
	if got := second.Outcome().Status; got != StatusCompleted {
		t.Fatalf("outcome = %+v, want completed: it saw a result", second.Outcome())
	}
	if got := second.TotalCost(); got != 0.02 {
		t.Fatalf("cost = %v, want 0.02", got)
	}
	for what, match := range map[string]func(event.Event) bool{
		"spawned":       func(ev event.Event) bool { return ev.Type == event.EventSpawned },
		"prompt":        actionSays("prompt_injected"),
		"turn 1":        actionSays("turn 1"),
		"turn 2":        actionSays("turn 2"),
		"cost of turns": func(ev event.Event) bool { return ev.Type == event.EventCost },
	} {
		want := 1
		if what == "cost of turns" {
			want = 2
		}
		if got := countEvents(t, runtimeDir, id, match); got != want {
			t.Errorf("%s logged %d times, want %d", what, got, want)
		}
	}
	if !waitGone(meta.Identity) {
		t.Fatal("the session host outlived its agent")
	}
}

// TestReattachRefusesASessionWithNoHostLeft: a session whose host is gone
// without recording an exit is not reattached.
func TestReattachRefusesASessionWithNoHostLeft(t *testing.T) {
	runtimeDir := t.TempDir()
	d := startTestDispatcher(t, runtimeDir)
	session, err := d.Dispatch(context.Background(), DispatchRequest{
		Name: "gone", Prompt: "Do the thing", Provider: "claude", Model: "fake",
		WorktreePath: t.TempDir(), AllowPrimaryCheckout: true,
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if err := session.ForceKill(); err != nil {
		t.Fatal(err)
	}
	meta, err := readProcessMetadata(filepath.Join(runtimeDir, "sessions", session.ID()))
	if err != nil {
		t.Fatal(err)
	}
	if !waitGone(meta.Identity) {
		t.Fatal("killed host still runs")
	}
	if _, err := d.Reattach(context.Background(), session.ID()); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("reattach = %v, want the host not running", err)
	}
}

func waitGone(id procx.Identity) bool {
	deadline := time.Now().Add(15 * time.Second)
	for id.Live() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}
