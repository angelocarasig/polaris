package loop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
)

// writeClaudeSession records the Claude session a mock session ran, as the
// real stream does in raw.ndjson.
func writeClaudeSession(t *testing.T, env orderWorktreeEnv, sessionID, claudeID string) {
	t.Helper()
	dir := filepath.Join(env.loop.runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"system","subtype":"init","session_id":"` + claudeID + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "raw.ndjson"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

func spawnWithCriteria(t *testing.T, env orderWorktreeEnv, id string) {
	t.Helper()
	ack := env.control(t, ControlCommand{
		Action: "agent-spawn", OrderID: "42", AgentID: id, Role: "student", Skill: "execute",
		Model: "claude-haiku-5-5", Goal: "zoom works", Criteria: []string{"zoom works on spreads"}, Branch: "sub",
	})
	if ack.Status != "ok" {
		t.Fatalf("spawn %s: %s", id, ack.Message)
	}
}

// TestAgentThatEndsWithoutAReportIsResumed resumes the agent's Claude
// conversation, telling it the goal is not met yet, when its session ends
// cleanly without a report; it finishes once it has reported.
func TestAgentThatEndsWithoutAReportIsResumed(t *testing.T) {
	env := newAgentEnv(t)
	spawnWithCriteria(t, env, "a")
	env.cycle(t)
	_, first := env.agentCall(t, "a")
	writeClaudeSession(t, env, first.id, "claude-uuid-1")

	first.complete("completed")
	env.cycle(t)
	call, second := env.agentCall(t, "a")
	if second == first {
		t.Fatal("no session resumed the agent")
	}
	if call.ResumeSessionID != "claude-uuid-1" {
		t.Fatalf("resume session = %q, want the first session's claude-uuid-1", call.ResumeSessionID)
	}
	for _, want := range []string{"Goal not met yet", "- zoom works on spreads", "polaris agent report"} {
		if !strings.Contains(call.Prompt, want) {
			t.Fatalf("resume prompt = %q, want it to contain %q", call.Prompt, want)
		}
	}
	agent := env.agent(t, "a")
	if agent.Status != state.AgentRunning || agent.SessionID != second.id || agent.Resumes != 1 {
		t.Fatalf("agent = %q on %q, resumes %d; want running on the resumed session, 1 resume", agent.Status, agent.SessionID, agent.Resumes)
	}

	env.report(t, "a")
	second.complete("completed")
	env.cycle(t)
	if got := env.agent(t, "a").Status; got != state.AgentDone {
		t.Fatalf("status after reporting = %q, want done", got)
	}
}

// TestNoResumeWhileTheLoopCannotRun leaves an agent whose session ended
// without a report alone while the loop is paused, draining or shutting
// down (its context cancelled): no session starts, and the agent is not
// failed. Once the loop runs again, it is resumed.
func TestNoResumeWhileTheLoopCannotRun(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		state State
		ctx   context.Context
	}{
		"paused":    {StatePaused, context.Background()},
		"draining":  {StateDraining, context.Background()},
		"cancelled": {StateRunning, cancelled},
	} {
		t.Run(name, func(t *testing.T) {
			env := newAgentEnv(t)
			spawnWithCriteria(t, env, "a")
			env.cycle(t)
			_, first := env.agentCall(t, "a")
			calls := len(env.rt.calls)

			first.complete("completed")
			env.loop.state = tc.state
			for range 2 {
				if err := env.loop.runAgents(tc.ctx); err != nil {
					t.Fatalf("runAgents: %v", err)
				}
			}
			if agent := env.agent(t, "a"); agent.Status != state.AgentRunning || agent.Resumes != 0 || len(env.rt.calls) != calls {
				t.Fatalf("agent %q, resumes %d, %d new sessions; want it left running for later, unresumed",
					agent.Status, agent.Resumes, len(env.rt.calls)-calls)
			}

			env.loop.state = StateRunning
			if err := env.loop.runAgents(context.Background()); err != nil {
				t.Fatalf("runAgents: %v", err)
			}
			_, second := env.agentCall(t, "a")
			if agent := env.agent(t, "a"); second == first || agent.Status != state.AgentRunning || agent.Resumes != 1 || agent.SessionID != second.id {
				t.Fatalf("agent %q on %q, resumes %d; want it resumed once the loop runs", agent.Status, agent.SessionID, agent.Resumes)
			}
		})
	}
}

// TestAgentWithoutAReportFailsAfterThreeResumes gives up after three
// resumes, failing the agent for the driver.
func TestAgentWithoutAReportFailsAfterThreeResumes(t *testing.T) {
	env := newAgentEnv(t)
	spawnWithCriteria(t, env, "a")
	env.cycle(t)
	for i := 0; i <= maxAgentResumes; i++ {
		_, session := env.agentCall(t, "a")
		session.complete("completed")
		env.cycle(t)
	}
	agent := env.agent(t, "a")
	if agent.Status != state.AgentFailed || agent.Resumes != maxAgentResumes {
		t.Fatalf("agent = %q after %d resumes, want failed after %d", agent.Status, agent.Resumes, maxAgentResumes)
	}
	if last := agent.Attempts[len(agent.Attempts)-1]; !strings.Contains(last.Error, "without a report") {
		t.Fatalf("last run error = %q", last.Error)
	}
}

// TestResumeWithoutAClaudeSessionStartsAfresh starts a new conversation,
// with the whole first prompt and the reminder, when the ended session
// recorded no Claude session to resume.
func TestResumeWithoutAClaudeSessionStartsAfresh(t *testing.T) {
	env := newAgentEnv(t)
	spawnWithCriteria(t, env, "a")
	env.cycle(t)
	_, first := env.agentCall(t, "a")
	first.complete("completed")
	env.cycle(t)
	call, _ := env.agentCall(t, "a")
	brief := agentwatch.BriefPath(env.loop.runtimeDir, "42", "a")
	if call.ResumeSessionID != "" || !strings.Contains(call.Prompt, brief) || !strings.Contains(call.Prompt, "Goal not met yet") {
		t.Fatalf("resume = %q, prompt %q; want a fresh session told its brief and that the goal is not met", call.ResumeSessionID, call.Prompt)
	}
}

// TestCrashedAgentIsNotResumed fails an agent whose session crashed: a
// resume would most likely crash the same way. The driver decides.
func TestCrashedAgentIsNotResumed(t *testing.T) {
	env := newAgentEnv(t)
	spawnWithCriteria(t, env, "a")
	env.cycle(t)
	_, session := env.agentCall(t, "a")
	session.complete("failed")
	env.cycle(t)
	if got := env.agent(t, "a"); got.Status != state.AgentFailed || got.Resumes != 0 {
		t.Fatalf("agent = %q, resumes %d; want failed, not resumed", got.Status, got.Resumes)
	}
}

// TestRequestingALiveAgentAgainKeepsItsBrief leaves the brief of a live
// agent alone when it is requested again, since the request changes
// nothing.
func TestRequestingALiveAgentAgainKeepsItsBrief(t *testing.T) {
	env := newAgentEnv(t)
	spawnWithCriteria(t, env, "a")
	path := agentwatch.BriefPath(env.loop.runtimeDir, "42", "a")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ack := env.control(t, ControlCommand{
		ID: "again", Action: "agent-spawn", OrderID: "42", AgentID: "a", Role: "student", Skill: "execute",
		Model: "claude-haiku-5-5", Goal: "something else", Branch: "sub",
	})
	if ack.Status != "ok" {
		t.Fatalf("spawn again: %s", ack.Message)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("brief rewritten:\n%s", after)
	}
}
