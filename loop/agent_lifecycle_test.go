package loop

import (
	"os"
	"slices"
	"strings"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
)

// spawnRole requests an agent of role on branch ("order" or "sub") with no
// model, so its role's default applies unless model is set.
func (e orderWorktreeEnv) spawnRole(t *testing.T, id, role, branch, model string) ControlAck {
	t.Helper()
	return e.control(t, ControlCommand{
		Action: "agent-spawn", OrderID: "42", AgentID: id, Role: role, Skill: "execute", Model: model,
		Goal: "map the reader", Branch: branch,
	})
}

// stopAndEnd stops a running agent and lets its session end.
func (e orderWorktreeEnv) stopAndEnd(t *testing.T, id string) {
	t.Helper()
	_, session := e.agentCall(t, id)
	if ack := e.control(t, ControlCommand{ID: "stop-" + id, Action: "agent-stop", OrderID: "42", AgentID: id}); ack.Status != "ok" {
		t.Fatalf("stop %s: %s", id, ack.Message)
	}
	e.cycle(t)
	session.complete("killed")
	e.cycle(t)
}

// TestSteerReopensAStoppedAgentThatNeverReported resumes the last Claude
// session of an agent that was stopped before it reported, as the
// recovered driver of ALE-1 tried with its stopped gatherer: the steer
// waits for the stopped session to end, then queues the agent, and its
// next session resumes the conversation with the message.
func TestSteerReopensAStoppedAgentThatNeverReported(t *testing.T) {
	env := newAgentEnv(t)
	if ack := env.spawnRole(t, "gatherer-1", "gatherer", "order", ""); ack.Status != "ok" {
		t.Fatalf("spawn: %s", ack.Message)
	}
	env.cycle(t)
	_, first := env.agentCall(t, "gatherer-1")
	writeClaudeSession(t, env, first.id, "claude-uuid-g1")

	if ack := env.control(t, ControlCommand{ID: "stop-g1", Action: "agent-stop", OrderID: "42", AgentID: "gatherer-1"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	env.cycle(t)
	steer := func(id string) ControlAck {
		return env.control(t, ControlCommand{ID: id, Action: "agent-steer", OrderID: "42", AgentID: "gatherer-1", Prompt: "carry on where you stopped"})
	}
	if ack := steer("steer-early"); ack.Status != "error" || !strings.Contains(ack.Message, "still stopping") {
		t.Fatalf("steer while the stopped session runs = %+v, want a refusal saying it is still stopping", ack)
	}
	first.complete("killed")
	env.cycle(t)
	if got := env.agent(t, "gatherer-1").Status; got != state.AgentStopped {
		t.Fatalf("status = %q, want stopped", got)
	}

	if ack := steer("steer-1"); ack.Status != "ok" {
		t.Fatalf("steer of the stopped agent: %s", ack.Message)
	}
	if a := env.agent(t, "gatherer-1"); a.Status != state.AgentQueued || a.ReopenPrompt != "carry on where you stopped" {
		t.Fatalf("agent after the steer = %q with %q, want queued with the message", a.Status, a.ReopenPrompt)
	}
	env.cycle(t)
	call, second := env.agentCall(t, "gatherer-1")
	if second == first {
		t.Fatal("no session reopened the agent")
	}
	if call.ResumeSessionID != "claude-uuid-g1" || !strings.Contains(call.Prompt, "carry on where you stopped") {
		t.Fatalf("reopened session resumes %q with %q, want claude-uuid-g1 and the message", call.ResumeSessionID, call.Prompt)
	}
	if a := env.agent(t, "gatherer-1"); a.Status != state.AgentRunning || len(a.Attempts) != 2 {
		t.Fatalf("agent = %q with %d attempts, want running on a second attempt", a.Status, len(a.Attempts))
	}
}

// TestSteerOfAStoppedAgentThatReportedIsRefused keeps a stopped agent whose
// report stands closed: it is spawned again, not reopened.
func TestSteerOfAStoppedAgentThatReportedIsRefused(t *testing.T) {
	env := newAgentEnv(t)
	env.spawnRole(t, "gatherer-1", "gatherer", "order", "")
	env.cycle(t)
	env.report(t, "gatherer-1")
	env.stopAndEnd(t, "gatherer-1")
	ack := env.control(t, ControlCommand{Action: "agent-steer", OrderID: "42", AgentID: "gatherer-1", Prompt: "more"})
	if ack.Status != "error" || !strings.Contains(ack.Message, "spawn it again") {
		t.Fatalf("steer of a stopped agent with a report = %+v, want a refusal", ack)
	}
}

// TestDiscardMarksAnOrderBranchAgent discards an agent that worked on the
// order branch by marking it, removing no worktree or branch, since they
// are the order's.
func TestDiscardMarksAnOrderBranchAgent(t *testing.T) {
	env := newAgentEnv(t)
	env.spawnRole(t, "gatherer-1", "gatherer", "order", "")
	env.cycle(t)
	discard := func(id string) ControlAck {
		return env.control(t, ControlCommand{ID: id, Action: "agent-discard", OrderID: "42", AgentID: "gatherer-1"})
	}
	if ack := discard("discard-live"); ack.Status != "error" || !strings.Contains(ack.Message, "stop it first") {
		t.Fatalf("discard of a live agent = %+v, want a refusal", ack)
	}
	env.stopAndEnd(t, "gatherer-1")
	cleanedBefore := len(env.wt.cleaned)

	ack := discard("discard-1")
	if ack.Status != "ok" {
		t.Fatalf("discard of a stopped order-branch agent: %s", ack.Message)
	}
	if !strings.Contains(string(ack.Result), "nothing") {
		t.Fatalf("discard result = %s, want it to say nothing was removed", ack.Result)
	}
	if !env.agent(t, "gatherer-1").Discarded {
		t.Fatal("gatherer-1 is not marked discarded")
	}
	if len(env.wt.cleaned) != cleanedBefore || len(env.wt.deletedBranches) != 0 {
		t.Fatalf("discard removed worktrees %v or branches %v, want none", env.wt.cleaned[cleanedBefore:], env.wt.deletedBranches)
	}
	log, err := os.ReadFile(agentwatch.LogPath(env.loop.runtimeDir, "42"))
	if err != nil || !strings.Contains(string(log), "discarded gatherer-1") || !strings.Contains(string(log), "nothing was removed") {
		t.Fatalf("log.md = %q, %v; want the discard logged", log, err)
	}
	if ack := discard("discard-2"); ack.Status != "ok" {
		t.Fatalf("second discard: %s, want it to change nothing", ack.Message)
	}
	if ack := env.control(t, ControlCommand{Action: "agent-steer", OrderID: "42", AgentID: "gatherer-1", Prompt: "x"}); ack.Status != "error" || !strings.Contains(ack.Message, "discarded") {
		t.Fatalf("steer of a discarded agent = %+v, want a refusal", ack)
	}
}

// TestReopenedMergedStudentIsToldWhereItsWorkIs prefixes the message that
// reopens a student whose branch is already merged into the order branch
// (its worktree removed with it) with where its work now is, and leaves a
// student whose work is not merged alone.
func TestReopenedMergedStudentIsToldWhereItsWorkIs(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	finish := func(id string) string {
		env.spawn(t, id, "sub")
		env.cycle(t)
		name := orderWorktreeName("42") + "--" + id
		env.wt.commits = map[string][]string{name: {"feat: zoom"}}
		_, session := env.agentCall(t, id)
		env.report(t, id)
		session.complete("completed")
		env.cycle(t)
		return name
	}
	merged := finish("student-1")
	env.wt.merged = map[string]bool{merged + "-sha-1": true}
	env.cycle(t)
	if _, err := os.Stat(env.loop.worktreePath(merged)); !os.IsNotExist(err) {
		t.Fatalf("merged student's worktree still there (%v); the test needs it removed as after a merge", err)
	}
	orderHead, _ := env.wt.Head(orderWorktreeName("42"))

	if ack := env.control(t, ControlCommand{ID: "steer-s1", Action: "agent-steer", OrderID: "42", AgentID: "student-1", Prompt: "fix R2-1"}); ack.Status != "ok" {
		t.Fatalf("reopen: %s", ack.Message)
	}
	want := "Your earlier work is merged into the order branch at " + shortSHA(orderHead) + "; start from there.\n\nfix R2-1"
	if got := env.agent(t, "student-1").ReopenPrompt; got != want {
		t.Fatalf("reopen message = %q, want %q", got, want)
	}

	env.wt.merged = nil
	finish("student-2")
	if ack := env.control(t, ControlCommand{ID: "steer-s2", Action: "agent-steer", OrderID: "42", AgentID: "student-2", Prompt: "fix R2-2"}); ack.Status != "ok" {
		t.Fatalf("reopen: %s", ack.Message)
	}
	if got := env.agent(t, "student-2").ReopenPrompt; got != "fix R2-2" {
		t.Fatalf("unmerged student's reopen message = %q, want the message alone", got)
	}
}

// TestSpawnRunsOnTheRolesModelAndEffort gives an agent its role's model and
// effort: [agents.roles.<role>] where set, else the built-in one. A --model
// the spawn passes doesn't change a role that has one, and a role with
// neither is refused.
func TestSpawnRunsOnTheRolesModelAndEffort(t *testing.T) {
	env := newAgentEnv(t)
	env.loop.config.Agents.Roles = map[string]config.AgentRoleConfig{"tester": {Model: "claude-opus-5-5", Effort: "high"}}

	tests := []struct {
		id, role, model, branch string
		wantModel, wantEffort   string
	}{
		{"gatherer-1", "gatherer", "", "order", "claude-opus-5-5", "low"},
		{"student-1", "student", "", "sub", "claude-haiku-5-5", "low"},
		{"teacher-1", "teacher", "", "order", "claude-opus-5-5", "medium"},
		{"tester-1", "tester", "", "sub", "claude-opus-5-5", "high"},
		{"student-2", "student", "claude-sonnet-5-5", "sub", "claude-haiku-5-5", "low"},
	}
	for _, tt := range tests {
		if ack := env.spawnRole(t, tt.id, tt.role, tt.branch, tt.model); ack.Status != "ok" {
			t.Fatalf("spawn %s: %s", tt.id, ack.Message)
		}
		if a := env.agent(t, tt.id); a.Model != tt.wantModel || a.Effort != tt.wantEffort {
			t.Errorf("%s runs on %q at %q, want %q at %q", tt.id, a.Model, a.Effort, tt.wantModel, tt.wantEffort)
		}
	}
	ack := env.spawnRole(t, "mystic-1", "mystic", "order", "")
	if ack.Status != "error" || !strings.Contains(ack.Message, "[agents.roles.mystic]") {
		t.Fatalf("spawn of a role with no default = %+v, want a refusal naming the config table", ack)
	}
	if slices.ContainsFunc(env.loop.canonical.Orders["42"].Agents, func(a state.AgentNode) bool { return a.ID == "mystic-1" }) {
		t.Fatal("refused spawn recorded the agent")
	}
}
