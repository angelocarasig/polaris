package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/agent"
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
	root := NewRootCmd(Build{})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), err
}

func TestAgentSpawnQueuesTheAgent(t *testing.T) {
	s := newAgentCLISession(t)
	writeTestFile(t, filepath.Join(s.caller, "notes.md"), "Start with ReaderView.\n")
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"order_id":"42","agent_id":"student-1","status":"queued"}`))

	out, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "claude-haiku-5-5",
		"--effort", "low", "--branch", "sub", "--goal", "zoom works", "--allow-markdown",
		"--criterion", "zoom works on spreads", "--criterion", "tests pass", "--input", "gatherer report",
		"--constraint", "no new dependencies", "--scope", "Reader/", "--report-format", "A list.", "--brief", "notes.md")
	if err != nil {
		t.Fatalf("spawn: %v\n%s", err, out)
	}
	cmd := f.only(t)
	want := loop.ControlCommand{
		ID: cmd.ID, At: cmd.At, Action: "agent-spawn", OrderID: "42", Role: "student", Skill: "learn",
		Model: "claude-haiku-5-5", Effort: "low", Branch: "sub", Goal: "zoom works", AllowMarkdown: true,
		Criteria: []string{"zoom works on spreads", "tests pass"}, Inputs: []string{"gatherer report"},
		Constraints: []string{"no new dependencies"}, Scope: []string{"Reader/"}, ReportFormat: "A list.",
		Notes: "Start with ReaderView.\n",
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
	newAgentCLISession(t)
	if _, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--goal", "g", "--brief", "missing.md"); err == nil ||
		!strings.Contains(err.Error(), "missing.md") {
		t.Fatalf("missing notes file: err = %v", err)
	}
	if _, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m"); err == nil ||
		!strings.Contains(err.Error(), "goal") {
		t.Fatalf("no goal: err = %v", err)
	}
	s := newAgentCLISession(t)
	startFakeLoop(t, s.runtimeDir, func(loop.ControlCommand) loop.ControlAck {
		return loop.ControlAck{Status: "error", Message: `order "42" has 6 live agents`}
	})
	out, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--goal", "g")
	if err == nil || !strings.Contains(err.Error(), "6 live agents") || !strings.Contains(out, `"status":"error"`) {
		t.Fatalf("refused spawn: err %v, out %q; want the loop's refusal printed and returned", err, out)
	}

	t.Setenv("POLARIS_ORDER_ID", "")
	if _, err := runAgentCmd(t, "spawn", "--role", "student", "--skill", "learn", "--model", "m", "--goal", "g"); err == nil ||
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
		{[]string{"discard", "student-1"}, loop.ControlCommand{Action: "agent-discard", OrderID: "42", AgentID: "student-1"}},
		{[]string{"discard", "student-1", "--force"}, loop.ControlCommand{Action: "agent-discard", OrderID: "42", AgentID: "student-1", Force: true}},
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
	wantPath := filepath.Join(s.runtimeDir, "orders", "42", "agents", "student-1", "report.md")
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

// TestAgentReportRefusesUnsafeIDs refuses an order or agent ID that is not
// a plain name before writing anything, so no ID can place the report
// outside the order's state.
func TestAgentReportRefusesUnsafeIDs(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"order", []string{"--order", "../../x", "--id", "student-1"}},
		{"agent", []string{"--id", "../../x"}},
		{"absolute agent", []string{"--id", "/tmp/x"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAgentCLISession(t)
			writeTestFile(t, filepath.Join(s.caller, "summary.md"), "# done")
			f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
			_, err := runAgentCmd(t, append([]string{"report", "--summary", "summary.md"}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), "not a valid ID") {
				t.Fatalf("err = %v, want an invalid ID refusal", err)
			}
			var written []string
			_ = filepath.WalkDir(filepath.Dir(s.project), func(path string, d os.DirEntry, _ error) error {
				if d != nil && !d.IsDir() && filepath.Base(path) == "report.md" {
					written = append(written, path)
				}
				return nil
			})
			if len(written) != 0 {
				t.Fatalf("wrote %v, want nothing", written)
			}
			time.Sleep(50 * time.Millisecond)
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.cmds) != 0 {
				t.Fatalf("sent %+v, want nothing", f.cmds)
			}
		})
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
	startFakeLoop(t, s.runtimeDir, okAck(`{}`))
	out, err := runAgentCmd(t, "watch", "--min", "10ms", "--max", "40ms")
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	var result struct {
		Stalled []struct {
			ID string `json:"id"`
		} `json:"stalled"`
		Changed []struct {
			ID string `json:"id"`
			To string `json:"to"`
		} `json:"changed"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Stalled) != 1 || result.Stalled[0].ID != "a" || result.Token == "" {
		t.Fatalf("watch output = %s, want agent a stalled and a token", out)
	}

	// The agent finishes between two watches: the next one, given the
	// token, reports it at once.
	writeAgentState(t, s.runtimeDir, state.AgentNode{
		ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentDone, SessionID: "s-a",
		Attempts: []state.AttemptNode{{AttemptID: "42-agent-a-0", SessionID: "s-a", Status: state.AttemptCompleted}},
	})
	out, err = runAgentCmd(t, "watch", "--since", result.Token)
	if err != nil {
		t.Fatalf("watch --since: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Changed) != 1 || result.Changed[0].To != "done" {
		t.Fatalf("watch --since output = %s, want a's change to done", out)
	}
	if _, err := runAgentCmd(t, "watch", "--since", "garbage!"); err == nil {
		t.Fatal("watch accepted a garbage token")
	}
}

// TestAgentWatchCarriesOnFromTheSavedToken starts from the order's saved
// token when --since is not given, and hands the loop its own token to save.
func TestAgentWatchCarriesOnFromTheSavedToken(t *testing.T) {
	s := newAgentCLISession(t)
	saved := agent.Token{Statuses: map[string]string{"a": "running"}, IntervalMillis: 60000}.Encode()
	writeTestFile(t, filepath.Join(s.runtimeDir, "orders", "42", "watch.json"), `{"token":"`+saved+`"}`)
	writeAgentState(t, s.runtimeDir, state.AgentNode{
		ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentDone, SessionID: "s-a",
		Attempts: []state.AttemptNode{{AttemptID: "42-agent-a-0", SessionID: "s-a", Status: state.AttemptCompleted}},
	})
	f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))

	out, err := runAgentCmd(t, "watch")
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	var result struct {
		Changed []struct {
			To string `json:"to"`
		} `json:"changed"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Changed) != 1 || result.Changed[0].To != "done" {
		t.Fatalf("watch output = %s, want a's change since the saved token", out)
	}
	cmd := f.only(t)
	if cmd.Action != "agent-watched" || cmd.OrderID != "42" || cmd.Value != result.Token {
		t.Fatalf("command = %+v, want the new token saved", cmd)
	}
}

// TestAgentWatchReturnsWithinItsBound makes one bounded wait per call, so
// a driver's watch fits in one Bash call: with nothing happening it returns
// "nothing changed" after its wait and the token is saved; the next call
// carries on from the saved token, waiting twice as long. A max over 9
// minutes is refused.
func TestAgentWatchReturnsWithinItsBound(t *testing.T) {
	s := newAgentCLISession(t)
	writeAgentState(t, s.runtimeDir, state.AgentNode{
		ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentRunning, SessionID: "s-a",
		LastActivity: time.Now().Add(time.Hour),
		Attempts:     []state.AttemptNode{{AttemptID: "42-agent-a-0", SessionID: "s-a", Status: state.AttemptRunning}},
	})
	// The loop saves each token it is handed, as agent-watched does.
	saveToken := func(cmd loop.ControlCommand) loop.ControlAck {
		data, err := agent.EncodeSavedToken(cmd.Value)
		if err == nil {
			err = os.WriteFile(agent.TokenPath(s.runtimeDir, "42", ""), data, 0o644)
		}
		if err != nil {
			return loop.ControlAck{ID: cmd.ID, Status: "error", Message: err.Error()}
		}
		return loop.ControlAck{ID: cmd.ID, Status: "ok"}
	}
	if err := os.MkdirAll(filepath.Join(s.runtimeDir, "orders", "42"), 0o755); err != nil {
		t.Fatal(err)
	}
	startFakeLoop(t, s.runtimeDir, saveToken)

	watch := func() (bool, int64, time.Duration) {
		t.Helper()
		start := time.Now()
		out, err := runAgentCmd(t, "watch", "--min", "40ms", "--max", "2s")
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		var result struct {
			NothingChanged bool   `json:"nothing_changed"`
			Token          string `json:"token"`
		}
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("watch output = %s: %v", out, err)
		}
		saved, err := agent.ReadSavedToken(s.runtimeDir, "42", "")
		if err != nil || saved == nil || saved.Encode() != result.Token {
			t.Fatalf("saved token = %+v, %v; want the token the watch printed", saved, err)
		}
		return result.NothingChanged, saved.IntervalMillis, elapsed
	}
	quiet, interval, elapsed := watch()
	if !quiet || interval != 40 || elapsed > 2*time.Second {
		t.Fatalf("first watch: nothing changed %v, interval %dms, took %v; want a quiet return after one 40ms wait", quiet, interval, elapsed)
	}
	quiet, interval, elapsed = watch()
	if !quiet || interval != 80 || elapsed > 2*time.Second {
		t.Fatalf("second watch: nothing changed %v, interval %dms, took %v; want it to carry on from the saved 40ms with 80ms", quiet, interval, elapsed)
	}
	if _, err := runAgentCmd(t, "watch", "--max", "10m"); err == nil || !strings.Contains(err.Error(), "9m") {
		t.Fatalf("watch --max 10m: %v, want a refusal naming the 9m bound", err)
	}
}

// TestAgentCommandsNameTheirCaller sends the calling agent's ID with the
// agent commands it runs, so the loop records a teacher as its student's
// spawner and knows who reopens an agent; the driver sends none.
func TestAgentCommandsNameTheirCaller(t *testing.T) {
	for _, args := range [][]string{
		{"spawn", "--id", "student-1", "--role", "student", "--skill", "learn", "--model", "m", "--goal", "g", "--branch", "sub"},
		{"steer", "student-1", "rename it"},
		{"discard", "student-1", "--reject"},
	} {
		t.Run(args[0], func(t *testing.T) {
			s := newAgentCLISession(t)
			t.Setenv("POLARIS_AGENT_ID", "tutor-1")
			f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
			if out, err := runAgentCmd(t, args...); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			if cmd := f.only(t); cmd.Caller != "tutor-1" {
				t.Fatalf("command = %+v, want caller tutor-1", cmd)
			}
			if args[0] == "discard" && !f.only(t).Reject {
				t.Fatal("discard --reject sent no reject")
			}
		})
	}
}

// TestAgentWatchByAnAgentWatchesOnlyItsAgents lets an agent, such as a
// teacher, watch only the agents it names, from a token of its own: it
// is not woken by the driver's other agents, and the loop saves its token
// apart from the driver's.
func TestAgentWatchByAnAgentWatchesOnlyItsAgents(t *testing.T) {
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "tutor-1")
	running := func(id string) state.AgentNode {
		return state.AgentNode{ID: id, Role: "student", Skill: "learn", Model: "m", Status: state.AgentRunning, SessionID: "s-" + id,
			LastActivity: time.Now().Add(time.Hour),
			Attempts:     []state.AttemptNode{{AttemptID: "42-agent-" + id + "-0", SessionID: "s-" + id, Status: state.AttemptRunning}}}
	}
	other := running("other-1")
	other.Status = state.AgentDone
	writeAgentState(t, s.runtimeDir, running("student-1"), other)
	// The driver's token last saw student-1 blocked and other-1 running: a
	// watch carrying on from it would report both changes.
	saved := agent.Token{Statuses: map[string]string{"student-1": "blocked", "other-1": "running"}, IntervalMillis: 40}.Encode()
	writeTestFile(t, filepath.Join(s.runtimeDir, "orders", "42", "watch.json"), `{"token":"`+saved+`"}`)
	f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))

	out, err := runAgentCmd(t, "watch", "--agent", "student-1", "--min", "20ms", "--max", "1s")
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	var result struct {
		NothingChanged bool   `json:"nothing_changed"`
		Token          string `json:"token"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.NothingChanged {
		t.Fatalf("watch output = %s, want nothing changed for student-1 alone", out)
	}
	token, err := agent.DecodeToken(result.Token)
	if err != nil || len(token.Statuses) != 1 || token.Statuses["student-1"] != "running" {
		t.Fatalf("token = %+v, %v; want student-1 alone", token, err)
	}
	if cmd := f.only(t); cmd.Action != "agent-watched" || cmd.AgentID != "tutor-1" {
		t.Fatalf("command = %+v, want the token saved as tutor-1's", cmd)
	}
}

// TestAgentSpawnSplitsAListOfInputs splits one --input value holding
// several existing paths, as the ALE-1 driver passed `--input "$A $B"`,
// on commas, newlines and whitespace, and keeps a path with a space in it
// whole; a value that is not all existing paths is kept as it is. It also
// sends no model when --model is left out, for the role's default.
func TestAgentSpawnSplitsAListOfInputs(t *testing.T) {
	s := newAgentCLISession(t)
	for _, name := range []string{"gather.md", "plan.md", "design review.md", "notes/wu1.md"} {
		writeTestFile(t, filepath.Join(s.caller, name), "x\n")
	}
	abs := filepath.Join(s.caller, "plan.md")
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"order_id":"42","agent_id":"teacher-2","status":"queued"}`))

	out, err := runAgentCmd(t, "spawn", "--role", "teacher", "--skill", "tutor", "--goal", "teach WU2",
		"--input", "gather.md "+abs,
		"--input", "design review.md,notes/wu1.md\ngather.md",
		"--input", "design review.md plan.md",
		"--input", "the gatherer's report")
	if err != nil {
		t.Fatalf("spawn: %v\n%s", err, out)
	}
	cmd := f.only(t)
	want := []string{"gather.md", abs, "design review.md", "notes/wu1.md", "gather.md", "design review.md", "plan.md", "the gatherer's report"}
	if !reflectEqualJSON(cmd.Inputs, want) {
		t.Fatalf("inputs = %q\nwant %q", cmd.Inputs, want)
	}
	if cmd.Model != "" {
		t.Fatalf("model = %q, want none so the loop picks the role's", cmd.Model)
	}
}

func reflectEqualJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}
