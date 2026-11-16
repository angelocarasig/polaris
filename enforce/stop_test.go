package enforce

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// stopHook is a Hook for agent a of order 42, whose canonical state is in
// a temp runtime directory holding agent.
func stopHook(t *testing.T, agent state.AgentNode, env map[string]string) Hook {
	t.Helper()
	runtimeDir := t.TempDir()
	st := state.State{Orders: map[string]state.OrderNode{"42": {OrderID: "42", Status: state.OrderActive, Agents: []state.AgentNode{agent}}}}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"POLARIS_ORDER_ID": "42", "POLARIS_AGENT_ID": "a"}
	for k, v := range env {
		vars[k] = v
	}
	return Hook{RuntimeDir: runtimeDir, Getenv: func(k string) string { return vars[k] }}
}

func runningAgent(reportPath string) state.AgentNode {
	return state.AgentNode{
		ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentRunning, SessionID: "s1",
		Goal: "zoom works", Criteria: []string{"zoom works on spreads"}, ReportPath: reportPath,
	}
}

// TestStopHookKeepsAnUnreportedAgentWorking blocks the stop of an agent
// that has not reported, telling it its goal and criteria.
func TestStopHookKeepsAnUnreportedAgentWorking(t *testing.T) {
	out := runHook(t, stopHook(t, runningAgent(""), nil), EventStop, `{"stop_hook_active":false}`)
	var got struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Decision != "block" {
		t.Fatalf("output = %q, want a block", out)
	}
	for _, want := range []string{"Goal not met yet", "zoom works", "- zoom works on spreads", "polaris agent report"} {
		if !strings.Contains(got.Reason, want) {
			t.Fatalf("reason = %q, want it to contain %q", got.Reason, want)
		}
	}
}

// TestStopHookLetsGo allows the stop of an agent that reported, of a
// session that is no agent, and of one already continuing because of a
// stop hook: Claude Code's continuation cap and Polaris's resume take over
// from there.
func TestStopHookLetsGo(t *testing.T) {
	tests := []struct {
		name  string
		agent state.AgentNode
		env   map[string]string
		input string
	}{
		{"reported", runningAgent("/r.md"), nil, `{"stop_hook_active":false}`},
		{"already continuing", runningAgent(""), nil, `{"stop_hook_active":true}`},
		{"not an agent", runningAgent(""), map[string]string{"POLARIS_AGENT_ID": ""}, `{"stop_hook_active":false}`},
		{"agent not in state", runningAgent(""), map[string]string{"POLARIS_AGENT_ID": "ghost"}, `{"stop_hook_active":false}`},
		{"agent stopped", func() state.AgentNode { a := runningAgent(""); a.Status = state.AgentStopped; return a }(), nil, `{"stop_hook_active":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out := runHook(t, stopHook(t, tt.agent, tt.env), EventStop, tt.input); out != "" {
				t.Fatalf("output = %q, want the stop allowed", out)
			}
		})
	}
}

// driverHook is a Hook for the session s-drive of order 42's drive stage
// (stage 1, after a finished work stage), with driver as the order's
// recorded driver.
func driverHook(t *testing.T, driver *state.DriverNode, stageStatus state.StageLifecycleStatus, env map[string]string) Hook {
	t.Helper()
	runtimeDir := t.TempDir()
	order := state.OrderNode{
		OrderID: "42", Status: state.OrderActive, Driver: driver,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "work", Status: state.StageCompleted},
			{StageIndex: 1, TaskKey: "drive", Kind: state.StageKindDrive, Status: stageStatus,
				Attempts: []state.AttemptNode{{AttemptID: "42-1-0", SessionID: "s-drive", Status: state.AttemptRunning}}},
		},
	}
	st := state.State{Orders: map[string]state.OrderNode{"42": order}}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"POLARIS_ORDER_ID": "42", "POLARIS_STAGE_INDEX": "1", "POLARIS_SESSION_ID": "s-drive"}
	for k, v := range env {
		vars[k] = v
	}
	return Hook{RuntimeDir: runtimeDir, Getenv: func(k string) string { return vars[k] }}
}

// TestStopHookKeepsTheDriverWorkingUntilOrderReady blocks a driver's stop
// until `polaris order ready` has been recorded for its own session,
// telling it what is left; an earlier round's driver being done does not
// count. A driver kept open in review runs a later drive stage than its
// POLARIS_STAGE_INDEX names, and is held to it all the same.
func TestStopHookKeepsTheDriverWorkingUntilOrderReady(t *testing.T) {
	for name, tt := range map[string]struct {
		driver *state.DriverNode
		env    map[string]string
	}{
		"no driver recorded":      {nil, nil},
		"an earlier round's done": {&state.DriverNode{SessionID: "s-old", Status: state.AgentDone}, nil},
		"a driver kept open in review on its next round": {&state.DriverNode{SessionID: "s-drive", Status: state.AgentRunning},
			map[string]string{"POLARIS_STAGE_INDEX": "0"}},
	} {
		t.Run(name, func(t *testing.T) {
			out := runHook(t, driverHook(t, tt.driver, state.StageRunning, tt.env), EventStop, `{"stop_hook_active":false}`)
			var got stopOutput
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.Decision != "block" {
				t.Fatalf("output = %q, want a block", out)
			}
			for _, want := range []string{"Order not ready yet", "polaris order ready", "log.md"} {
				if !strings.Contains(got.Reason, want) {
					t.Fatalf("reason = %q, want it to contain %q", got.Reason, want)
				}
			}
		})
	}
}

// TestStopHookLetsTheDriverGo allows a driver's stop once order ready is
// recorded for its session, when it is already continuing because of a
// stop hook, and for a session that is not the running drive stage's.
func TestStopHookLetsTheDriverGo(t *testing.T) {
	ready := &state.DriverNode{SessionID: "s-drive", Status: state.AgentDone}
	tests := []struct {
		name   string
		driver *state.DriverNode
		status state.StageLifecycleStatus
		env    map[string]string
		input  string
	}{
		{"order ready", ready, state.StageRunning, nil, `{"stop_hook_active":false}`},
		{"already continuing", nil, state.StageRunning, nil, `{"stop_hook_active":true}`},
		{"another session", nil, state.StageRunning, map[string]string{"POLARIS_SESSION_ID": "s-other"}, `{"stop_hook_active":false}`},
		{"stage not running", nil, state.StageFailed, nil, `{"stop_hook_active":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out := runHook(t, driverHook(t, tt.driver, tt.status, tt.env), EventStop, tt.input); out != "" {
				t.Fatalf("output = %q, want the stop allowed", out)
			}
		})
	}
}

func TestSessionSettingsInstallTheStopHook(t *testing.T) {
	var settings struct {
		Hooks map[string][]settingsMatcher `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(SessionSettings("/bin/polaris")), &settings); err != nil {
		t.Fatal(err)
	}
	stop := settings.Hooks["Stop"]
	if len(stop) != 1 || len(stop[0].Hooks) != 1 || !strings.HasSuffix(stop[0].Hooks[0].Command, "enforce hook stop") {
		t.Fatalf("Stop hooks = %+v, want polaris enforce hook stop", stop)
	}
}
