package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/loop"
)

// agentCLISession is a project with a running order 42, called from a
// directory of the order's worktree, as the driver runs.
type agentCLISession struct {
	project, runtimeDir, caller string
}

func newAgentCLISession(t *testing.T) agentCLISession {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := agentCLISession{project: filepath.Join(base, "project"), caller: filepath.Join(base, "wt")}
	s.runtimeDir = filepath.Join(s.project, ".polaris", "state")
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"), "mode = \"auto\"\n")
	if err := os.MkdirAll(s.caller, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(s.caller); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLARIS_PROJECT_DIR", s.project)
	t.Setenv("POLARIS_ORDER_ID", "42")
	t.Setenv("POLARIS_AGENT_ID", "")
	return s
}

// fakeLoop answers control commands like the loop: it reads control.ndjson,
// records each command and appends the ack answer gives it.
type fakeLoop struct {
	mu   sync.Mutex
	cmds []loop.ControlCommand
}

func startFakeLoop(t *testing.T, runtimeDir string, answer func(loop.ControlCommand) loop.ControlAck) *fakeLoop {
	t.Helper()
	f := &fakeLoop{}
	done := make(chan struct{})
	stopped := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		<-stopped
	})
	go func() {
		defer close(stopped)
		controlPath := filepath.Join(runtimeDir, "control.ndjson")
		// The fake never truncates the file, so it cannot lose a command
		// appended while it reads; it skips the lines it handled.
		handled := 0
		for {
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
			data, err := os.ReadFile(controlPath)
			// Only whole lines: one being appended is read next time.
			data = data[:bytes.LastIndexByte(data, '\n')+1]
			if err != nil || len(bytes.TrimSpace(data)) == 0 {
				continue
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			fresh := lines[handled:]
			handled = len(lines)
			for _, line := range fresh {
				var cmd loop.ControlCommand
				if json.Unmarshal([]byte(line), &cmd) != nil {
					continue
				}
				f.mu.Lock()
				f.cmds = append(f.cmds, cmd)
				f.mu.Unlock()
				ack := answer(cmd)
				ack.ID, ack.Action = cmd.ID, cmd.Action
				line, _ := json.Marshal(ack)
				file, err := os.OpenFile(filepath.Join(runtimeDir, "control-ack.ndjson"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err == nil {
					_, _ = file.Write(append(line, '\n'))
					_ = file.Close()
				}
			}
		}
	}()
	return f
}

func (f *fakeLoop) only(t *testing.T) loop.ControlCommand {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cmds) != 1 {
		t.Fatalf("loop got %d commands, want 1: %+v", len(f.cmds), f.cmds)
	}
	return f.cmds[0]
}

func okAck(result string) func(loop.ControlCommand) loop.ControlAck {
	return func(loop.ControlCommand) loop.ControlAck {
		return loop.ControlAck{Status: "ok", Result: json.RawMessage(result)}
	}
}

func runAgentCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return runRootCmd(t, append([]string{"agent"}, args...)...)
}

// runRootCmd runs polaris with args, returning its stdout.
func runRootCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()
	root := NewRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), err
}

func TestAgentSpawnQueuesTheAgent(t *testing.T) {
	s := newAgentCLISession(t)
	writeTestFile(t, filepath.Join(s.caller, "brief.md"), "# brief")
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"order_id":"42","agent_id":"student-1","status":"queued"}`))

	out, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "claude-haiku-5-5",
		"--effort", "low", "--brief", "brief.md", "--branch", "sub", "--goal", "zoom works", "--allow-markdown")
	if err != nil {
		t.Fatalf("spawn: %v\n%s", err, out)
	}
	cmd := f.only(t)
	want := loop.ControlCommand{
		ID: cmd.ID, At: cmd.At, Action: "agent-spawn", OrderID: "42", Role: "student", Skill: "learn",
		Model: "claude-haiku-5-5", Effort: "low", BriefPath: filepath.Join(s.caller, "brief.md"),
		Branch: "sub", Goal: "zoom works", AllowMarkdown: true,
	}
	if !reflectEqualJSON(cmd, want) {
		t.Fatalf("command = %+v\nwant %+v", cmd, want)
	}
	var ack loop.ControlAck
	if err := json.Unmarshal([]byte(out), &ack); err != nil || ack.Status != "ok" || !strings.Contains(string(ack.Result), "student-1") {
		t.Fatalf("output = %q, want the ack with the agent id", out)
	}
}

func TestAgentSpawnRefusals(t *testing.T) {
	s := newAgentCLISession(t)
	if _, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--brief", "missing.md"); err == nil ||
		!strings.Contains(err.Error(), "missing.md") {
		t.Fatalf("missing brief: err = %v", err)
	}
	writeTestFile(t, filepath.Join(s.caller, "brief.md"), "# brief")
	startFakeLoop(t, s.runtimeDir, func(loop.ControlCommand) loop.ControlAck {
		return loop.ControlAck{Status: "error", Message: `order "42" has 6 live agents`}
	})
	out, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--brief", "brief.md")
	if err == nil || !strings.Contains(err.Error(), "6 live agents") || !strings.Contains(out, `"status":"error"`) {
		t.Fatalf("refused spawn: err %v, out %q; want the loop's refusal printed and returned", err, out)
	}

	t.Setenv("POLARIS_ORDER_ID", "")
	if _, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--brief", "brief.md"); err == nil ||
		!strings.Contains(err.Error(), "--order") {
		t.Fatalf("no order: err = %v", err)
	}
}

func TestAgentSteerStopAndMergeSendTheirCommands(t *testing.T) {
	tests := []struct {
		args []string
		want loop.ControlCommand
	}{
		{[]string{"steer", "student-1", "use the new API"}, loop.ControlCommand{Action: "agent-steer", OrderID: "42", AgentID: "student-1", Prompt: "use the new API"}},
		{[]string{"stop", "student-1", "--reason", "not needed"}, loop.ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "student-1", Prompt: "not needed"}},
		{[]string{"merge", "student-1", "--order", "43"}, loop.ControlCommand{Action: "agent-merge", OrderID: "43", AgentID: "student-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			s := newAgentCLISession(t)
			f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
			if out, err := runAgentCmd(t, tt.args...); err != nil {
				t.Fatalf("%v: %v\n%s", tt.args, err, out)
			}
			cmd := f.only(t)
			tt.want.ID, tt.want.At = cmd.ID, cmd.At
			if !reflectEqualJSON(cmd, tt.want) {
				t.Fatalf("command = %+v, want %+v", cmd, tt.want)
			}
		})
	}
}

// TestAgentReportCopiesTheSummaryIntoState keeps the report with the order's
// state, where it outlives the agent's worktree, and registers that copy.
func TestAgentReportCopiesTheSummaryIntoState(t *testing.T) {
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "student-1")
	writeTestFile(t, filepath.Join(s.caller, "summary.md"), "# done\nzoom works")
	f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))

	if out, err := runAgentCmd(t, "report", "--summary", "summary.md", "--blocked"); err != nil {
		t.Fatalf("report: %v\n%s", err, out)
	}
	cmd := f.only(t)
	wantPath := filepath.Join(s.runtimeDir, "orders", "42", "student-1", "report.md")
	if cmd.Action != "agent-report" || cmd.AgentID != "student-1" || cmd.ReportPath != wantPath || !cmd.Blocked {
		t.Fatalf("command = %+v, want a blocked report at %s", cmd, wantPath)
	}
	if data, err := os.ReadFile(wantPath); err != nil || string(data) != "# done\nzoom works" {
		t.Fatalf("report copy = %q, %v", data, err)
	}

	t.Setenv("POLARIS_AGENT_ID", "")
	if _, err := runAgentCmd(t, "report", "--summary", "summary.md"); err == nil || !strings.Contains(err.Error(), "POLARIS_AGENT_ID") {
		t.Fatalf("report outside an agent: err = %v", err)
	}
}

func writeAgentState(t *testing.T, runtimeDir string, agents ...state.AgentNode) {
	t.Helper()
	st := state.State{
		Orders:        map[string]state.OrderNode{"42": {OrderID: "42", Status: state.OrderActive, Agents: agents}},
		Mode:          state.RunModeAuto,
		SchemaVersion: statever.Current,
		LastEventID:   "1",
	}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
}

func TestAgentStatusPrintsTheAgents(t *testing.T) {
	s := newAgentCLISession(t)
	writeAgentState(t, s.runtimeDir,
		state.AgentNode{ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentQueued},
		state.AgentNode{ID: "b", Role: "tester", Skill: "test", Model: "m", Status: state.AgentDone, ReportPath: "r.md"},
	)
	out, err := runAgentCmd(t, "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var all []map[string]any
	if err := json.Unmarshal([]byte(out), &all); err != nil || len(all) != 2 || all[1]["report_path"] != "r.md" {
		t.Fatalf("status output = %s", out)
	}
	out, err = runAgentCmd(t, "status", "b")
	var one map[string]any
	if err != nil || json.Unmarshal([]byte(out), &one) != nil || one["id"] != "b" || one["status"] != "done" {
		t.Fatalf("status b: %v, %s", err, out)
	}
	if _, err := runAgentCmd(t, "status", "ghost"); err == nil {
		t.Fatal("status of an unknown agent succeeded")
	}
}

func TestAgentWatchReturnsOnAStall(t *testing.T) {
	s := newAgentCLISession(t)
	writeAgentState(t, s.runtimeDir, state.AgentNode{
		ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentRunning, SessionID: "s-a",
		LastActivity: time.Now().Add(-time.Hour),
		Attempts:     []state.AttemptNode{{AttemptID: "42-agent-a-0", SessionID: "s-a", Status: state.AttemptRunning}},
	})
	out, err := runAgentCmd(t, "watch", "--min", "10ms", "--max", "40ms")
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	var result struct {
		Stalled []struct {
			ID string `json:"id"`
		} `json:"stalled"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Stalled) != 1 || result.Stalled[0].ID != "a" {
		t.Fatalf("watch output = %s, want agent a stalled", out)
	}
}

func reflectEqualJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}
