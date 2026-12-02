package loop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
)

// TestPairsFillTheCap counts a teacher and its student as 2 of the order's
// MaxLiveAgents live agents: once pairs and a lone teacher fill it, one
// more agent is refused.
func TestPairsFillTheCap(t *testing.T) {
	env := newAgentEnv(t)
	for i := 1; i <= state.MaxLiveAgents/2; i++ {
		tutor, student := fmt.Sprintf("tutor-%d", i), fmt.Sprintf("student-%d", i)
		for _, cmd := range []ControlCommand{
			{AgentID: tutor, Role: "teacher", Skill: "tutor", Branch: "order"},
			{AgentID: student, Role: "student", Skill: "learn", Branch: "sub", Caller: tutor},
		} {
			cmd.ID, cmd.Action, cmd.OrderID, cmd.Model, cmd.Goal = "spawn-"+cmd.AgentID, "agent-spawn", "42", "m", "unit"
			if ack := env.control(t, cmd); ack.Status != "ok" {
				t.Fatalf("spawn %s: %s", cmd.AgentID, ack.Message)
			}
		}
	}
	if state.MaxLiveAgents%2 == 1 {
		ack := env.control(t, ControlCommand{ID: "spawn-tutor-lone", Action: "agent-spawn", OrderID: "42", AgentID: "tutor-lone",
			Role: "teacher", Skill: "tutor", Model: "m", Goal: "unit", Branch: "order"})
		if ack.Status != "ok" {
			t.Fatalf("spawn tutor-lone: %s", ack.Message)
		}
	}
	ack := env.control(t, ControlCommand{ID: "spawn-tutor-over", Action: "agent-spawn", OrderID: "42", AgentID: "tutor-over",
		Role: "teacher", Skill: "tutor", Model: "m", Goal: "unit", Branch: "order"})
	if ack.Status != "error" || !strings.Contains(ack.Message, fmt.Sprintf("%d live agents", state.MaxLiveAgents)) {
		t.Fatalf("an agent past the cap: %+v, want the cap refusal", ack)
	}
}

// TestTeacherAndStudentPair runs one work unit as the drive pipeline does:
// the driver starts a teacher; the teacher starts its student on a
// sub-branch through the order's agent cap; the student reports; the
// teacher sends a correction, which resumes the student's conversation on
// the same branch; the student reports again; the teacher passes the unit;
// the driver merges the student's branch and finishes the order.
func TestTeacherAndStudentPair(t *testing.T) {
	env := newAgentEnv(t)
	n := 0
	control := func(cmd ControlCommand) {
		t.Helper()
		n++
		cmd.ID = cmd.Action + "-" + cmd.AgentID + "-" + string(rune('a'+n))
		cmd.OrderID = "42"
		if ack := env.control(t, cmd); ack.Status != "ok" {
			t.Fatalf("%s %s: %s", cmd.Action, cmd.AgentID, ack.Message)
		}
	}
	finish := func(id string) {
		t.Helper()
		_, session := env.agentCall(t, id)
		control(ControlCommand{Action: "agent-report", AgentID: id, ReportPath: "/r/" + id + ".md"})
		session.complete("completed")
		env.cycle(t)
		if got := env.agent(t, id).Status; got != state.AgentDone {
			t.Fatalf("%s %q after reporting, want done", id, got)
		}
	}

	control(ControlCommand{Action: "agent-spawn", AgentID: "tutor-1", Role: "teacher", Skill: "tutor",
		Model: "claude-opus-5-5", Effort: "medium", Goal: "unit 1 passes its criteria", Branch: "order"})
	env.cycle(t)
	control(ControlCommand{Action: "agent-spawn", AgentID: "student-1", Role: "student", Skill: "learn", Caller: "tutor-1",
		Model: "claude-haiku-5-5", Effort: "low", Goal: "pinch zoom works", Criteria: []string{"go test ./reader passes"}, Branch: "sub"})
	env.cycle(t)
	if got := env.agent(t, "student-1").SpawnedBy; got != "tutor-1" {
		t.Fatalf("student-1 spawned by %q, want its teacher tutor-1", got)
	}
	// The teacher's watch, run with --agent student-1, reads its student
	// alone, not the driver's other agents.
	seen, err := agentwatch.Read(env.loop.runtimeDir, "42", "student-1")
	if err != nil || len(seen) != 1 || seen[0].ID != "student-1" {
		t.Fatalf("teacher's read = %+v, %v; want student-1 alone", seen, err)
	}

	name := orderWorktreeName("42") + "--student-1"
	call, first := env.agentCall(t, "student-1")
	if call.Model != "claude-haiku-5-5" || call.ReasoningLevel != "low" || call.WorktreePath != env.loop.worktreePath(name) {
		t.Fatalf("student dispatch = model %q effort %q in %q", call.Model, call.ReasoningLevel, call.WorktreePath)
	}
	// A role skill is no stage, but its agent still gets its folder.
	if dir := call.EnvVars["POLARIS_SKILL_DIR"]; dir != "/skills/learn" {
		t.Fatalf("student POLARIS_SKILL_DIR = %q, want /skills/learn", dir)
	}
	writeClaudeSession(t, env, first.id, "claude-student-1")
	env.wt.commits = map[string][]string{name: {"feat: add pinch zoom"}}
	finish("student-1")

	control(ControlCommand{Action: "agent-steer", AgentID: "student-1", Caller: "tutor-1", Prompt: "Rename Zoom to Pinch in reader/zoom.go."})
	env.cycle(t)
	call, second := env.agentCall(t, "student-1")
	if second == first || call.ResumeSessionID != "claude-student-1" || !strings.Contains(call.Prompt, "Rename Zoom to Pinch in reader/zoom.go.") ||
		call.WorktreePath != env.loop.worktreePath(name) {
		t.Fatalf("correction dispatch = resume %q, prompt %q, worktree %q; want the student's conversation resumed on its branch",
			call.ResumeSessionID, call.Prompt, call.WorktreePath)
	}
	if got := env.agent(t, "student-1"); got.Status != state.AgentRunning || got.ReportPath != "" || len(got.Attempts) != 2 {
		t.Fatalf("corrected student = %+v, want running a second attempt with no report yet", got)
	}
	env.wt.commits[name] = append(env.wt.commits[name], "refactor: rename Zoom to Pinch")
	finish("student-1")

	finish("tutor-1")

	// The order worktree is a real repository here, holding the student's
	// branch, so the merge runs git.
	orderBranch := env.loop.canonical.Orders["42"].Delivery.Branch
	repo := env.loop.worktreePath(orderWorktreeName("42"))
	gitIn(t, repo, "init", "-q", "-b", orderBranch)
	writeFileIn(t, repo, "README.md", "# order\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")
	gitIn(t, repo, "checkout", "-q", "-b", env.agent(t, "student-1").Branch, orderBranch)
	writeFileIn(t, repo, "zoom.go", "package reader\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "feat: add pinch zoom")
	gitIn(t, repo, "checkout", "-q", orderBranch)
	control(ControlCommand{Action: "agent-merge", AgentID: "student-1"})
	if _, err := os.Stat(filepath.Join(repo, "zoom.go")); err != nil {
		t.Fatalf("the student's work is not on the order branch: %v", err)
	}
	env.wt.merged = map[string]bool{name + "-sha-2": true}
	env.orderReady(t)
}
