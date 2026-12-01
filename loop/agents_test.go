package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/commitmsg"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/worktree"
)

// newAgentEnv runs order 42's driver stage, so the order has its branch and
// worktree and agents can be spawned for it.
func newAgentEnv(t *testing.T) orderWorktreeEnv {
	t.Helper()
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "drive", "execute", "claude", "claude-opus-5-5"))
	env.cycle(t)
	if order := env.loop.canonical.Orders["42"]; order.Delivery == nil || order.Delivery.Branch == "" {
		t.Fatalf("order 42 has no branch after its first dispatch: %+v", order.Delivery)
	}
	return env
}

// newWorkStageAgentEnv runs order 42's one stage, a work stage rather than
// a drive stage, so a writer agent may still be live when it finishes.
func newWorkStageAgentEnv(t *testing.T) orderWorktreeEnv {
	t.Helper()
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.cycle(t)
	if order := env.loop.canonical.Orders["42"]; order.Delivery == nil || order.Delivery.Branch == "" {
		t.Fatalf("order 42 has no branch after its first dispatch: %+v", order.Delivery)
	}
	return env
}

func (e orderWorktreeEnv) control(t *testing.T, cmd ControlCommand) ControlAck {
	t.Helper()
	if cmd.ID == "" {
		cmd.ID = "cmd-" + cmd.Action + "-" + cmd.AgentID
	}
	return e.loop.applyControlCommand(cmd)
}

func (e orderWorktreeEnv) spawn(t *testing.T, id, branch string) {
	t.Helper()
	ack := e.control(t, ControlCommand{
		Action: "agent-spawn", OrderID: "42", AgentID: id, Role: "student", Skill: "execute",
		Model: "claude-haiku-5-5", Effort: "low", Goal: "zoom works", Branch: branch,
	})
	if ack.Status != "ok" {
		t.Fatalf("spawn %s: %s", id, ack.Message)
	}
}

// report registers a report for a running agent, so its session's end
// finishes it.
func (e orderWorktreeEnv) report(t *testing.T, id string) {
	t.Helper()
	if ack := e.control(t, ControlCommand{Action: "agent-report", OrderID: "42", AgentID: id, ReportPath: "/r/" + id + ".md"}); ack.Status != "ok" {
		t.Fatalf("report %s: %s", id, ack.Message)
	}
}

func (e orderWorktreeEnv) agent(t *testing.T, id string) state.AgentNode {
	t.Helper()
	for _, a := range e.loop.canonical.Orders["42"].Agents {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("agent %s not in order 42", id)
	return state.AgentNode{}
}

// agentCall returns the dispatch request of the agent's last session.
func (e orderWorktreeEnv) agentCall(t *testing.T, id string) (loopruntime.DispatchRequest, *mockSession) {
	t.Helper()
	for i := len(e.rt.calls) - 1; i >= 0; i-- {
		if e.rt.calls[i].EnvVars["POLARIS_AGENT_ID"] == id {
			return e.rt.calls[i], e.rt.sessions[i]
		}
	}
	t.Fatalf("no session dispatched for agent %s", id)
	return loopruntime.DispatchRequest{}, nil
}

// TestAgentsGetTheirOwnScratch gives every agent a scratch directory of
// its own, made before its session starts, so two agents never share a
// temporary path.
func TestAgentsGetTheirOwnScratch(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "student-1", "sub")
	env.spawn(t, "student-2", "sub")
	env.cycle(t)

	seen := map[string]bool{}
	for _, id := range []string{"student-1", "student-2"} {
		call, _ := env.agentCall(t, id)
		scratch := call.EnvVars["POLARIS_SCRATCH"]
		if want := filepath.Join(agentwatch.AgentDir(env.loop.runtimeDir, "42", id), "scratch"); scratch != want {
			t.Fatalf("%s POLARIS_SCRATCH = %q, want %q", id, scratch, want)
		}
		if info, err := os.Stat(scratch); err != nil || !info.IsDir() {
			t.Fatalf("%s scratch %s does not exist: %v", id, scratch, err)
		}
		if seen[scratch] {
			t.Fatalf("%s shares scratch %s", id, scratch)
		}
		seen[scratch] = true
	}
}

func TestSpawnRunsAnAgentOnASubBranch(t *testing.T) {
	env := newAgentEnv(t)
	orderBranch := env.loop.canonical.Orders["42"].Delivery.Branch

	ack := env.control(t, ControlCommand{
		Action: "agent-spawn", OrderID: "42", Role: "student", Skill: "execute", Model: "claude-haiku-5-5",
		Effort: "low", Branch: "sub", AllowMarkdown: true,
		Goal: "Pinch zoom works.", Criteria: []string{"zoom works on spreads", "tests pass"},
		Inputs: []string{"gatherer report"}, Constraints: []string{"no new dependencies"},
		Scope: []string{"Reader/"}, Notes: "Start with ReaderView.",
	})
	if ack.Status != "ok" {
		t.Fatalf("spawn: %s", ack.Message)
	}
	var result struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal(ack.Result, &result); err != nil || result.AgentID != "student-1" {
		t.Fatalf("result = %s, want the generated id student-1", ack.Result)
	}
	if got := env.agent(t, "student-1").Status; got != state.AgentQueued {
		t.Fatalf("status before the cycle = %q, want queued", got)
	}
	// The loop writes the brief from the spawn, where the agent reads it.
	briefPath := agentwatch.BriefPath(env.loop.runtimeDir, "42", "student-1")
	brief, err := os.ReadFile(briefPath)
	if err != nil {
		t.Fatalf("brief: %v", err)
	}
	wantBrief := agentwatch.RenderBrief(agentwatch.Brief{
		OrderID: "42", AgentID: "student-1", Role: "student", Goal: "Pinch zoom works.",
		Criteria: []string{"zoom works on spreads", "tests pass"}, Inputs: []string{"gatherer report"},
		Constraints: []string{"no new dependencies"}, Scope: []string{"Reader/"}, Notes: "Start with ReaderView.",
	})
	if string(brief) != wantBrief {
		t.Fatalf("brief.md:\n%s\nwant:\n%s", brief, wantBrief)
	}
	if got := env.agent(t, "student-1"); got.BriefPath != briefPath || !reflect.DeepEqual(got.Criteria, []string{"zoom works on spreads", "tests pass"}) {
		t.Fatalf("agent brief %q, criteria %q", got.BriefPath, got.Criteria)
	}

	env.cycle(t)
	call, session := env.agentCall(t, "student-1")
	worktreeName := orderWorktreeName("42") + "--student-1"
	if call.WorktreePath != env.loop.worktreePath(worktreeName) || call.Model != "claude-haiku-5-5" ||
		call.ReasoningLevel != "low" || call.Skill != "execute" || call.Runtime != "process" {
		t.Fatalf("dispatch = %+v", call)
	}
	for key, want := range map[string]string{
		"POLARIS_ORDER_ID": "42", "POLARIS_AGENT_ID": "student-1", "POLARIS_ROLE": "student",
		"POLARIS_BRIEF": briefPath, "POLARIS_ALLOW_MD": "1", "POLARIS_TASK_KEY": "execute",
	} {
		if got := call.EnvVars[key]; got != want {
			t.Errorf("env %s = %q, want %q", key, got, want)
		}
	}
	for _, want := range []string{briefPath, "Pinch zoom works.", "- tests pass", "polaris agent report"} {
		if !strings.Contains(call.Prompt, want) {
			t.Fatalf("prompt = %q, want it to contain %q", call.Prompt, want)
		}
	}
	if strings.Contains(call.Prompt, "[order:") {
		t.Fatalf("prompt = %q has an order tag", call.Prompt)
	}
	created := env.wt.createOpts[len(env.wt.createOpts)-1]
	if env.wt.created[len(env.wt.created)-1] != worktreeName ||
		created != (worktree.CreateOpts{Branch: orderBranch + "--student-1", From: orderBranch}) {
		t.Fatalf("worktree %v %+v, want %s off %s", env.wt.created, created, worktreeName, orderBranch)
	}
	agent := env.agent(t, "student-1")
	if agent.Status != state.AgentRunning || agent.SessionID != session.ID() || agent.Worktree != worktreeName {
		t.Fatalf("agent = %+v, want running in its session and worktree", agent)
	}
	if !containsString(env.loop.liveSessionIDs(), session.ID()) {
		t.Fatalf("live sessions %v miss the agent's", env.loop.liveSessionIDs())
	}

	env.report(t, "student-1")
	session.complete("completed")
	env.cycle(t)
	if got := env.agent(t, "student-1").Status; got != state.AgentDone {
		t.Fatalf("status after the session ended = %q, want done", got)
	}
	if containsString(env.loop.liveSessionIDs(), session.ID()) {
		t.Fatal("ended agent session still tracked")
	}
}

func TestAgentOnTheOrderBranchSharesTheOrderWorktree(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "reviewer-1", "order")
	env.cycle(t)
	call, _ := env.agentCall(t, "reviewer-1")
	if call.WorktreePath != env.loop.worktreePath(orderWorktreeName("42")) {
		t.Fatalf("worktree = %s, want the order's", call.WorktreePath)
	}
}

func TestAgentSessionFailureAndSpawnFailure(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.cycle(t)
	_, session := env.agentCall(t, "a")
	session.complete("failed")
	env.cycle(t)
	agent := env.agent(t, "a")
	if agent.Status != state.AgentFailed || !strings.Contains(agent.Attempts[0].Error, "failed") {
		t.Fatalf("agent = %+v, want failed with the session's status", agent)
	}

	env.rt.dispatchErr = errors.New("claude not found")
	env.spawn(t, "b", "sub")
	env.cycle(t)
	agent = env.agent(t, "b")
	if agent.Status != state.AgentFailed || len(agent.Attempts) != 1 || !strings.Contains(agent.Attempts[0].Error, "claude not found") {
		t.Fatalf("agent = %+v, want failed with the spawn error", agent)
	}
}

// TestQueuedAgentIsSpawnedAfterACrash covers a crash between recording
// agent_requested and starting its session: the effect is in the ledger as
// done, so the session must come from the queued agent in canonical state.
func TestQueuedAgentIsSpawnedAfterACrash(t *testing.T) {
	env := newAgentEnv(t)
	if err := env.loop.emitOrderEvent(ingest.EventAgentRequested, map[string]any{
		"order_id": "42", "agent_id": "a", "role": "student", "skill": "execute", "model": "claude-haiku-5-5", "branch": "sub",
	}); err != nil {
		t.Fatalf("emit agent_requested: %v", err)
	}

	restarted := newOrderWorktreeEnvAt(t, env.loop.projectDir)
	if err := restarted.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	restarted.cycle(t)
	if _, session := restarted.agentCall(t, "a"); restarted.agent(t, "a").SessionID != session.ID() {
		t.Fatalf("agent = %+v, want running in the session the restarted loop started", restarted.agent(t, "a"))
	}
}

// TestRestartFailsAgentsItCannotSee fails an agent the canonical state shows
// running when the loop starts: its session belonged to the loop that died.
func TestRestartFailsAgentsItCannotSee(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.cycle(t)

	restarted := newOrderWorktreeEnvAt(t, env.loop.projectDir)
	if err := restarted.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	agent := restarted.agent(t, "a")
	if agent.Status != state.AgentFailed || !strings.Contains(agent.Attempts[len(agent.Attempts)-1].Error, "restart") {
		t.Fatalf("agent = %+v, want failed by the restart", agent)
	}
}

// TestRetrySurvivesTheOldSessionsExit stops an agent and requests it again
// under the same ID in one control batch. The old session is stopped; the
// retry, a writer in the same worktree, waits until the old session has
// left and then runs; the old session's exit does not end it.
func TestRetrySurvivesTheOldSessionsExit(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.cycle(t)
	_, old := env.agentCall(t, "a")

	if ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "a"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	env.spawn(t, "a", "sub")
	env.cycle(t)
	if old.status != "terminated" {
		t.Fatalf("old session %q, want terminated", old.status)
	}
	if got := env.agent(t, "a").Status; got != state.AgentQueued {
		t.Fatalf("retry = %q while the old session still stops, want queued", got)
	}

	old.complete("terminated")
	env.cycle(t)
	_, retry := env.agentCall(t, "a")
	if retry == old {
		t.Fatal("the retry did not start once the old session left")
	}
	if got := env.agent(t, "a"); got.Status != state.AgentRunning || got.SessionID != retry.id {
		t.Fatalf("after the old session exited, agent = %q on %q; want the retry running on %q", got.Status, got.SessionID, retry.id)
	}
	if !containsString(env.loop.liveSessionIDs(), retry.id) || containsString(env.loop.liveSessionIDs(), old.id) {
		t.Fatalf("live sessions = %v, want the retry's and not the old one", env.loop.liveSessionIDs())
	}
}

// TestStageCompletionWaitsForTheOrderBranchWriter holds a finished stage
// running while a writer agent works on the order branch, since committing
// then would sweep in the writer's unfinished files; once the writer ends,
// the stage commits everything and completes. A read-only agent does not
// hold it back.
func TestStageCompletionWaitsForTheOrderBranchWriter(t *testing.T) {
	for _, tt := range []struct {
		role string
		held bool
	}{{"student", true}, {"reviewer", false}} {
		t.Run(tt.role, func(t *testing.T) {
			// A drive stage cannot end with a live agent (order ready refuses
			// one, and no agent starts after it), so the stage is a work
			// stage.
			env := newWorkStageAgentEnv(t)
			name := orderWorktreeName("42")
			env.wt.dirty = map[string]bool{name: true}
			drive := env.driveSession(t)
			ack := env.control(t, ControlCommand{
				Action: "agent-spawn", OrderID: "42", AgentID: "w", Role: tt.role, Skill: "execute",
				Model: "claude-haiku-5-5", Goal: "write the change", Branch: "order",
			})
			if ack.Status != "ok" {
				t.Fatalf("spawn: %s", ack.Message)
			}
			env.cycle(t)
			drive.complete("completed")
			env.cycle(t)
			env.cycle(t)

			stage := func() state.StageLifecycleStatus { return env.loop.canonical.Orders["42"].Stages[0].Status }
			if !tt.held {
				if stage() != state.StageCompleted || len(env.wt.commits[name]) == 0 {
					t.Fatalf("stage %q, commits %v; want completed and committed at once", stage(), env.wt.commits[name])
				}
				return
			}
			if stage() != state.StageRunning || len(env.wt.commits[name]) != 0 {
				t.Fatalf("stage %q, commits %v; want held running and uncommitted while the writer works", stage(), env.wt.commits[name])
			}

			_, writer := env.agentCall(t, "w")
			env.report(t, "w")
			writer.complete("completed")
			env.cycle(t)
			if stage() != state.StageCompleted || len(env.wt.commits[name]) == 0 {
				t.Fatalf("stage %q, commits %v; want completed and committed once the writer ended", stage(), env.wt.commits[name])
			}
		})
	}
}

// TestAgentDiscardRemovesAbandonedWork drops a stopped agent's sub-branch
// work the driver gave up on: its worktree and branch go, the order's log
// says so, and order ready no longer counts its commits as unmerged. It
// refuses a live or done agent, a session still stopping, and a dirty
// worktree unless forced.
func TestAgentDiscardRemovesAbandonedWork(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	env.spawn(t, "a", "sub")
	env.cycle(t)
	name := orderWorktreeName("42") + "--a"
	branch := env.agent(t, "a").Branch
	n := 0
	discard := func(force bool) ControlAck {
		n++
		return env.control(t, ControlCommand{ID: fmt.Sprintf("discard-%d", n), Action: "agent-discard", OrderID: "42", AgentID: "a", Force: force})
	}
	refused := func(why, want string, force bool) {
		t.Helper()
		if ack := discard(force); ack.Status != "error" || !strings.Contains(ack.Message, want) {
			t.Fatalf("%s: discard = %+v, want a refusal saying %q", why, ack, want)
		}
	}
	refused("live agent", "stop it first", false)

	env.wt.commits = map[string][]string{name: {"feat: half a zoom"}}
	_, session := env.agentCall(t, "a")
	if ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "a"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	env.cycle(t)
	refused("session still stopping", "still stopping", false)
	session.complete("killed")
	env.cycle(t)

	env.registerProof(t, time.Now())
	if ack := env.control(t, ControlCommand{ID: "ready-1", Action: "order-ready", OrderID: "42"}); ack.Status != "error" || !strings.Contains(ack.Message, "polaris agent merge a") {
		t.Fatalf("order ready before the discard: %+v, want a's unmerged commits named", ack)
	}

	env.wt.dirty = map[string]bool{name: true}
	refused("dirty worktree", "--force", false)
	if ack := discard(true); ack.Status != "ok" {
		t.Fatalf("discard --force: %s", ack.Message)
	}
	if _, err := os.Stat(env.loop.worktreePath(name)); err == nil {
		t.Fatal("a's worktree outlived the discard")
	}
	if !slices.Contains(env.wt.deletedBranches, branch) {
		t.Fatalf("deleted branches %v, want a's %s", env.wt.deletedBranches, branch)
	}
	if !env.agent(t, "a").Discarded {
		t.Fatal("a is not marked discarded")
	}
	log, err := os.ReadFile(agentwatch.LogPath(env.loop.runtimeDir, "42"))
	if err != nil || !strings.Contains(string(log), "discarded a") {
		t.Fatalf("log.md = %q, %v; want the discard logged", log, err)
	}
	if ack := env.control(t, ControlCommand{ID: "ready-2", Action: "order-ready", OrderID: "42"}); ack.Status != "ok" {
		t.Fatalf("order ready after the discard: %s", ack.Message)
	}
}

// TestAgentDiscardOfAnAgentThatNeverStarted says a sub-branch agent that
// never started has nothing to discard, rather than calling it an
// order-branch agent.
func TestAgentDiscardOfAnAgentThatNeverStarted(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	if ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "a"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	ack := env.control(t, ControlCommand{Action: "agent-discard", OrderID: "42", AgentID: "a"})
	if ack.Status != "error" || !strings.Contains(ack.Message, "never started") {
		t.Fatalf("discard of an agent that never started = %+v, want it said", ack)
	}
}

// TestAgentDiscardOfADoneAgentNeedsReject discards a finished agent's
// unmerged work only when the driver rejects it with --reject, and never
// work the order branch already holds.
func TestAgentDiscardOfADoneAgentNeedsReject(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	env.spawn(t, "a", "sub")
	env.cycle(t)
	name := orderWorktreeName("42") + "--a"
	env.wt.commits = map[string][]string{name: {"feat: zoom the wrong way"}}
	_, session := env.agentCall(t, "a")
	env.report(t, "a")
	session.complete("completed")
	env.cycle(t)
	n := 0
	discard := func(reject bool) ControlAck {
		n++
		return env.control(t, ControlCommand{ID: fmt.Sprintf("discard-%d", n), Action: "agent-discard", OrderID: "42", AgentID: "a", Reject: reject})
	}

	if ack := discard(false); ack.Status != "error" || !strings.Contains(ack.Message, "--reject") || !strings.Contains(ack.Message, "polaris agent merge a") {
		t.Fatalf("discard of a done agent without --reject = %+v, want a refusal naming --reject and merge", ack)
	}
	env.wt.merged = map[string]bool{name + "-sha-1": true}
	if ack := discard(true); ack.Status != "error" || !strings.Contains(ack.Message, "merged") {
		t.Fatalf("discard --reject of merged work = %+v, want a refusal", ack)
	}
	env.wt.merged = nil
	if ack := discard(true); ack.Status != "ok" {
		t.Fatalf("discard --reject: %s", ack.Message)
	}
	if !env.agent(t, "a").Discarded {
		t.Fatal("rejected agent a is not marked discarded")
	}
	log, err := os.ReadFile(agentwatch.LogPath(env.loop.runtimeDir, "42"))
	if err != nil || !strings.Contains(string(log), "rejected") {
		t.Fatalf("log.md = %q, %v; want the rejection logged", log, err)
	}
}

// TestAgentSpawnRefusesAnUnknownSkill refuses an agent whose skill the
// registry does not have, naming the skill, before anything is recorded:
// its session could not load it.
func TestAgentSpawnRefusesAnUnknownSkill(t *testing.T) {
	env := newAgentEnv(t)
	for _, skill := range []string{"nosuch", ""} {
		ack := env.control(t, ControlCommand{
			ID: "spawn-" + skill, Action: "agent-spawn", OrderID: "42", AgentID: "a", Role: "student", Skill: skill,
			Model: "claude-haiku-5-5", Goal: "zoom works", Branch: "sub",
		})
		if ack.Status != "error" || !strings.Contains(ack.Message, fmt.Sprintf("skill %q", skill)) {
			t.Fatalf("spawn with skill %q: %+v, want a refusal naming it", skill, ack)
		}
	}
	if agents := env.loop.canonical.Orders["42"].Agents; len(agents) != 0 {
		t.Fatalf("agents = %+v, want none recorded", agents)
	}
}

// TestHeldStageIsNotRepairedEveryCycle keeps the session meta repair off a
// stage whose completion is held for the order-branch writer: its session
// meta reads exited, but the stage already finished, so the repair must not
// forward it to the scheduler, enqueue its completion again or kill it.
func TestHeldStageIsNotRepairedEveryCycle(t *testing.T) {
	env, drive := newHeldStageEnv(t)
	env.writeSessionMeta(t, drive.id, `{"status":"exited"}`)
	for range 3 {
		if err := env.loop.enqueueTerminalActiveCompletions(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case result := <-env.loop.completionBuf.completions:
		t.Fatalf("the held stage's completion was enqueued again: %+v", result)
	default:
	}
	if drive.status != "completed" {
		t.Fatalf("held drive session status = %q, want it left completed, not killed", drive.status)
	}
}

// TestIdleWriterReleasesAHeldStage bounds the hold: a writer whose session
// keeps working keeps the stage held, but once it has had no activity for
// heldWriterIdleLimit it fails with the reason, and the stage completes.
func TestIdleWriterReleasesAHeldStage(t *testing.T) {
	env, _ := newHeldStageEnv(t)
	_, writer := env.agentCall(t, "w")
	start := time.Now()
	stage := func() state.StageLifecycleStatus { return env.loop.canonical.Orders["42"].Stages[0].Status }

	env.writeSessionMeta(t, writer.id, fmt.Sprintf(`{"status":"running","last_activity":%q}`, start.Add(heldWriterIdleLimit).Format(time.RFC3339Nano)))
	env.loop.deps.Now = func() time.Time { return start.Add(heldWriterIdleLimit + time.Minute) }
	env.cycle(t)
	if got := env.agent(t, "w"); got.Status != state.AgentRunning || stage() != state.StageRunning {
		t.Fatalf("writer %q, stage %q; want a writer with recent output left running and the stage held", got.Status, stage())
	}

	env.loop.deps.Now = func() time.Time { return start.Add(2*heldWriterIdleLimit + time.Minute) }
	env.cycle(t)
	got := env.agent(t, "w")
	reason := ""
	if n := len(got.Attempts); n > 0 {
		reason = got.Attempts[n-1].Error
	}
	if got.Status != state.AgentFailed || !strings.Contains(reason, "no activity for") || !strings.Contains(reason, "finished stage waited") {
		t.Fatalf("writer %q (%q); want failed for its idleness while the stage waited", got.Status, reason)
	}
	if stage() != state.StageCompleted {
		t.Fatalf("stage %q, want completed once the idle writer failed", stage())
	}
	if writer.status != "terminated" {
		t.Fatalf("idle writer's session %q, want it stopped", writer.status)
	}
}

// TestIdleWriterIsLeftAloneWhileTheLoopCannotRun does not fail an idle
// order-branch writer while the loop is paused or draining: its idleness
// may be the pause's doing. Once the loop runs again, the bound applies.
func TestIdleWriterIsLeftAloneWhileTheLoopCannotRun(t *testing.T) {
	for _, paused := range []State{StatePaused, StateDraining} {
		t.Run(string(paused), func(t *testing.T) {
			env, _ := newHeldStageEnv(t)
			later := time.Now().Add(2*heldWriterIdleLimit + time.Minute)
			env.loop.deps.Now = func() time.Time { return later }
			env.loop.state = paused
			if err := env.loop.failIdleHeldWriters(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := env.agent(t, "w").Status; got != state.AgentRunning {
				t.Fatalf("writer %q while the loop is %s, want it left running", got, paused)
			}

			env.loop.state = StateRunning
			if err := env.loop.failIdleHeldWriters(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := env.agent(t, "w").Status; got != state.AgentFailed {
				t.Fatalf("writer %q once the loop runs, want it failed for its idleness", got)
			}
		})
	}
}

// newHeldStageEnv starts order 42 with a writer on the order branch and its
// work stage finished, so the stage's completion is held for the writer.
func newHeldStageEnv(t *testing.T) (orderWorktreeEnv, *mockSession) {
	t.Helper()
	env := newWorkStageAgentEnv(t)
	env.wt.dirty = map[string]bool{orderWorktreeName("42"): true}
	stage := env.driveSession(t)
	env.spawn(t, "w", "order")
	env.cycle(t)
	stage.complete("completed")
	env.cycle(t)
	env.cycle(t)
	if _, held := env.loop.cooks.heldCompletions["42"]; !held {
		t.Fatal("the stage's completion is not held for the writer")
	}
	return env, stage
}

// TestHeldStageIsPublishedWithItsWriter tells the issue page which stage is
// held and which writer it waits for, and clears it once released.
func TestHeldStageIsPublishedWithItsWriter(t *testing.T) {
	env, _ := newHeldStageEnv(t)
	env.loop.publishState()
	want := []HeldStage{{OrderID: "42", StageIndex: 0, WriterID: "w"}}
	if got := env.loop.State().HeldStages; !reflect.DeepEqual(got, want) {
		t.Fatalf("held stages = %+v, want %+v", got, want)
	}
	_, writer := env.agentCall(t, "w")
	env.report(t, "w")
	writer.complete("completed")
	env.cycle(t)
	env.loop.publishState()
	if got := env.loop.State().HeldStages; len(got) != 0 {
		t.Fatalf("held stages after the writer ended = %+v, want none", got)
	}
}

// writeSessionMeta writes a session's meta.json as the monitor would.
func (e orderWorktreeEnv) writeSessionMeta(t *testing.T, sessionID, meta string) {
	t.Helper()
	dir := filepath.Join(e.loop.runtimeDir, "sessions", sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

// driveSession returns the session of order 42's drive stage.
func (e orderWorktreeEnv) driveSession(t *testing.T) *mockSession {
	t.Helper()
	var drive *mockSession
	for i, call := range e.rt.calls {
		if call.Skill != "schedule" && call.EnvVars["POLARIS_AGENT_ID"] == "" {
			drive = e.rt.sessions[i]
		}
	}
	if drive == nil {
		t.Fatal("no drive stage session")
	}
	return drive
}

// TestReportRefusesUncommittedSubBranchWork refuses a done report from an
// agent whose own sub-branch worktree has uncommitted changes: its merge
// would leave them behind, and nobody else commits in that worktree. The
// message names the files and says to commit them. A blocked report is
// taken: the agent stopped part-way, and its teacher reads the worktree.
func TestReportRefusesUncommittedSubBranchWork(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	env.spawn(t, "a", "sub")
	env.cycle(t)
	name := orderWorktreeName("42") + "--a"
	env.wt.dirty = map[string]bool{name: true}
	env.wt.dirtyFiles = map[string][]string{name: {"cmd/web/index.html"}}

	ack := env.control(t, ControlCommand{Action: "agent-report", OrderID: "42", AgentID: "a", ReportPath: "/r/a.md"})
	if ack.Status != "error" || !strings.Contains(ack.Message, "cmd/web/index.html") || !strings.Contains(ack.Message, "commit") {
		t.Fatalf("report with uncommitted work = %s %q; want it refused, naming the file and saying to commit", ack.Status, ack.Message)
	}
	if got := env.agent(t, "a").ReportPath; got != "" {
		t.Fatalf("refused report recorded as %q", got)
	}
	if ack := env.control(t, ControlCommand{ID: "blocked", Action: "agent-report", OrderID: "42", AgentID: "a", ReportPath: "/r/a-blocked.md", Blocked: true}); ack.Status != "ok" {
		t.Fatalf("blocked report with uncommitted work: %s", ack.Message)
	}
	env.wt.dirty = nil
	if ack := env.control(t, ControlCommand{ID: "clean", Action: "agent-report", OrderID: "42", AgentID: "a", ReportPath: "/r/a.md"}); ack.Status != "ok" {
		t.Fatalf("report once committed: %s", ack.Message)
	}
}

// TestKeptWorktreeWarnsOncePerChange warns about a done agent's dirty
// worktree only once its order has ended, as designed: while the order is
// active, its teacher or driver may still reopen the agent to commit. It
// warns once for each set of changes, not on every cycle.
func TestKeptWorktreeWarnsOncePerChange(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	var logs lockedBuffer
	env.loop.logger = slog.New(slog.NewTextHandler(&logs, nil))
	env.spawn(t, "a", "sub")
	env.cycle(t)
	name := orderWorktreeName("42") + "--a"
	_, session := env.agentCall(t, "a")
	env.report(t, "a")
	session.complete("completed")
	env.wt.dirty = map[string]bool{name: true}
	env.wt.dirtyFiles = map[string][]string{name: {"cmd/web/index.html"}}
	warnings := func() int { return logs.count("agent worktree kept") }
	for range 3 {
		env.cycle(t)
	}
	if n := warnings(); n != 0 {
		t.Fatalf("warned %d times about a done agent's dirty worktree in an active order; want none", n)
	}

	if err := env.loop.emitOrderEvent(ingest.EventOrderCancelled, map[string]any{"order_id": "42"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		env.cycle(t)
	}
	if n := warnings(); n != 1 {
		t.Fatalf("warned %d times over 3 cycles of an ended order; want once", n)
	}
	env.wt.dirtyFiles[name] = []string{"cmd/web/index.html", "cmd/web/app.js"}
	for range 3 {
		env.cycle(t)
	}
	if n := warnings(); n != 2 {
		t.Fatalf("warned %d times once the changes grew; want once more, 2 in all", n)
	}
}

// TestFinishedAgentWorktreesAreRemoved removes a sub-branch worktree once
// its agent has ended and its branch, holding commits of its own, is merged
// into the order branch, deleting the merged branch; and when the order
// ends, keeping the branch. It never removes a worktree a session still
// runs in, or one with uncommitted changes, and a branch with no commits of
// its own is not merged, however it compares.
func TestFinishedAgentWorktreesAreRemoved(t *testing.T) {
	env := newAgentEnv(t)
	env.wt.root = env.loop.projectDir
	for _, id := range []string{"a", "b", "c"} {
		env.spawn(t, id, "sub")
	}
	env.cycle(t)
	name := func(id string) string { return orderWorktreeName("42") + "--" + id }
	exists := func(id string) bool {
		_, err := os.Stat(env.loop.worktreePath(name(id)))
		return err == nil
	}
	for _, id := range []string{"a", "b", "c"} {
		if !exists(id) {
			t.Fatalf("%s's worktree missing after start", id)
		}
		if got, want := env.agent(t, id).BaseSHA, name(id)+"-sha-0"; got != want {
			t.Fatalf("%s's base = %q, want its branch's start %q", id, got, want)
		}
	}
	lastCleanup := func() worktree.CleanupOpts { return env.wt.cleanupOpts[len(env.wt.cleanupOpts)-1] }

	// a commits, reports and ends.
	env.wt.commits = map[string][]string{name("a"): {"feat: zoom"}}
	_, sessionA := env.agentCall(t, "a")
	env.report(t, "a")
	sessionA.complete("completed")
	env.cycle(t)
	if !exists("a") {
		t.Fatal("removed a's worktree before its branch was merged")
	}
	env.wt.merged = map[string]bool{name("a") + "-sha-1": true}
	env.wt.dirty = map[string]bool{name("a"): true}
	env.cycle(t)
	if !exists("a") {
		t.Fatal("removed a's worktree with uncommitted changes")
	}
	env.wt.dirty = nil
	env.cycle(t)
	if exists("a") {
		t.Fatal("a's worktree outlived the merge")
	}
	if got := lastCleanup(); !got.Force || got.KeepBranch {
		t.Fatalf("cleanup opts = %+v, want the merged branch deleted", got)
	}

	// c fails without a commit: its head is its start, which the order
	// branch holds, but that is no merge.
	env.wt.merged[name("c")+"-sha-0"] = true
	_, sessionC := env.agentCall(t, "c")
	sessionC.complete("failed")
	env.cycle(t)
	if !exists("c") {
		t.Fatal("removed c's worktree as merged, though it has no commits")
	}

	// The order ends: b's session is still stopping and its worktree dirty.
	_, sessionB := env.agentCall(t, "b")
	if err := env.loop.emitOrderEvent(ingest.EventOrderCancelled, map[string]any{"order_id": "42"}); err != nil {
		t.Fatal(err)
	}
	env.wt.dirty = map[string]bool{name("b"): true}
	env.cycle(t)
	if !exists("b") {
		t.Fatal("removed b's worktree while its session was still stopping")
	}
	if exists("c") {
		t.Fatal("c's clean worktree outlived its order")
	}
	if got := lastCleanup(); !got.KeepBranch {
		t.Fatalf("cleanup opts = %+v, want c's branch kept", got)
	}
	sessionB.complete("terminated")
	env.cycle(t)
	if !exists("b") {
		t.Fatal("removed b's dirty worktree when its order ended")
	}
	// The kept worktree is written in the order's log, once, and warned
	// about in the snapshot until it is gone.
	pathB := env.loop.worktreePath(name("b"))
	env.cycle(t)
	logMD, err := os.ReadFile(agentwatch.LogPath(env.loop.runtimeDir, "42"))
	if err != nil {
		t.Fatalf("order log: %v", err)
	}
	if n := strings.Count(string(logMD), pathB); n != 1 {
		t.Fatalf("log.md names b's worktree %d times, want once:\n%s", n, logMD)
	}
	if warnings := env.loop.State().Warnings; !anyContains(warnings, pathB) {
		t.Fatalf("warnings = %q, want one naming %s", warnings, pathB)
	}
	env.wt.dirty = nil
	env.cycle(t)
	if exists("b") {
		t.Fatal("b's worktree outlived its order once clean")
	}
	if warnings := env.loop.State().Warnings; anyContains(warnings, pathB) {
		t.Fatalf("warnings = %q still name the removed worktree", warnings)
	}
}

// anyContains reports whether any item of list contains s.
func anyContains(list []string, s string) bool {
	for _, v := range list {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}

// TestNewWriterWaitsForTheStoppedOneToLeave keeps a writer queued while a
// stopped writer's session, still stopping, works in the same worktree, so
// two writers never edit it at once; a read-only agent need not wait.
func TestNewWriterWaitsForTheStoppedOneToLeave(t *testing.T) {
	env := newAgentEnv(t)
	spawnOnOrderBranch := func(id, role string) {
		t.Helper()
		ack := env.control(t, ControlCommand{
			ID: "spawn-" + id, Action: "agent-spawn", OrderID: "42", AgentID: id, Role: role, Skill: "execute",
			Model: "claude-haiku-5-5", Goal: "work", Branch: "order",
		})
		if ack.Status != "ok" {
			t.Fatalf("spawn %s: %s", id, ack.Message)
		}
	}
	spawnOnOrderBranch("w1", "student")
	env.cycle(t)
	_, old := env.agentCall(t, "w1")

	if ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "w1"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	spawnOnOrderBranch("w2", "student")
	spawnOnOrderBranch("r1", "reviewer")
	env.cycle(t)
	if got := env.agent(t, "w2").Status; got != state.AgentQueued {
		t.Fatalf("w2 = %q while w1's session still stops, want queued", got)
	}
	if got := env.agent(t, "r1").Status; got != state.AgentRunning {
		t.Fatalf("r1 = %q, want a reviewer started at once", got)
	}

	old.complete("terminated")
	env.cycle(t)
	if got := env.agent(t, "w2").Status; got != state.AgentRunning {
		t.Fatalf("w2 = %q after w1's session left, want running", got)
	}
}

// TestGeneratedAgentIDIsASlugOfTheRole makes an ID fit for branch and
// worktree names from any role.
func TestGeneratedAgentIDIsASlugOfTheRole(t *testing.T) {
	env := newAgentEnv(t)
	for role, want := range map[string]string{"UI Tester": "ui-tester-1", "  pilot ": "pilot-1", "Ünïcode__Role!": "n-code-role-1", "!!!": "agent-1"} {
		ack := env.control(t, ControlCommand{
			ID: "spawn-" + want, Action: "agent-spawn", OrderID: "42", Role: role, Skill: "execute",
			Model: "claude-haiku-5-5", Goal: "test it", Branch: "sub",
		})
		if ack.Status != "ok" {
			t.Fatalf("role %q: %s", role, ack.Message)
		}
		var result map[string]string
		if err := json.Unmarshal(ack.Result, &result); err != nil || result["agent_id"] != want {
			t.Fatalf("role %q: result %s, want agent_id %q", role, ack.Result, want)
		}
	}
}

// TestWatchedSavesTheOrdersWatchToken keeps the driver's last watch token
// with the order's state, so a driver that lost it carries on from it.
func TestWatchedSavesTheOrdersWatchToken(t *testing.T) {
	env := newAgentEnv(t)
	token := agentwatch.Token{Statuses: map[string]string{"a": "running"}, IntervalMillis: 120000}.Encode()
	if ack := env.control(t, ControlCommand{Action: "agent-watched", OrderID: "42", Value: token}); ack.Status != "ok" {
		t.Fatalf("agent-watched: %s", ack.Message)
	}
	saved, err := agentwatch.ReadSavedToken(env.loop.runtimeDir, "42", "")
	if err != nil || saved == nil || saved.IntervalMillis != 120000 || saved.Statuses["a"] != "running" {
		t.Fatalf("saved token = %+v, %v", saved, err)
	}

	// An agent watching, such as a teacher watching its student, keeps a
	// token of its own and leaves the driver's alone. Only an agent of the
	// order may keep one.
	own := agentwatch.Token{Statuses: map[string]string{"student-1": "running"}, IntervalMillis: 30000}.Encode()
	if ack := env.control(t, ControlCommand{ID: "watched-ghost", Action: "agent-watched", OrderID: "42", AgentID: "../ghost", Value: own}); ack.Status != "error" {
		t.Fatalf("agent-watched by an agent the order lacks: %+v", ack)
	}
	if ack := env.control(t, ControlCommand{ID: "spawn-tutor", Action: "agent-spawn", OrderID: "42", AgentID: "tutor-1", Role: "teacher",
		Skill: "tutor", Model: "claude-opus-5-5", Goal: "unit 1", Branch: "order"}); ack.Status != "ok" {
		t.Fatalf("spawn tutor-1: %s", ack.Message)
	}
	if ack := env.control(t, ControlCommand{ID: "watched-tutor", Action: "agent-watched", OrderID: "42", AgentID: "tutor-1", Value: own}); ack.Status != "ok" {
		t.Fatalf("agent-watched by tutor-1: %s", ack.Message)
	}
	if theirs, err := agentwatch.ReadSavedToken(env.loop.runtimeDir, "42", "tutor-1"); err != nil || theirs == nil || theirs.Statuses["student-1"] != "running" {
		t.Fatalf("tutor-1's token = %+v, %v", theirs, err)
	}
	if driver, err := agentwatch.ReadSavedToken(env.loop.runtimeDir, "42", ""); err != nil || driver == nil || driver.IntervalMillis != 120000 {
		t.Fatalf("driver's token after tutor-1 watched = %+v, %v; want it unchanged", driver, err)
	}
	for _, cmd := range []ControlCommand{
		{Action: "agent-watched", OrderID: "42", Value: "garbage!"},
		{Action: "agent-watched", OrderID: "99", Value: token},
	} {
		if ack := env.control(t, cmd); ack.Status != "error" {
			t.Errorf("%+v accepted", cmd)
		}
	}
}

func TestStopAndOrderEndTerminateAgentSessions(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.spawn(t, "b", "sub")
	env.cycle(t)
	_, sessionA := env.agentCall(t, "a")
	_, sessionB := env.agentCall(t, "b")

	ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "a", Prompt: "not needed"})
	if ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	env.cycle(t)
	if env.agent(t, "a").Status != state.AgentStopped || sessionA.status != "terminated" {
		t.Fatalf("agent a %q, session %q; want stopped and terminated", env.agent(t, "a").Status, sessionA.status)
	}

	if err := env.loop.emitOrderEvent(ingest.EventOrderCancelled, map[string]any{"order_id": "42"}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	env.cycle(t)
	if env.agent(t, "b").Status != state.AgentStopped || sessionB.status != "terminated" {
		t.Fatalf("agent b %q, session %q; want stopped with its order and terminated", env.agent(t, "b").Status, sessionB.status)
	}
}

func TestSteerAndReportControls(t *testing.T) {
	env := newAgentEnv(t)
	ctrl := &mockController{steerable: true}
	env.rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		s := &steerableSession{mockSession: &mockSession{id: req.Name + "-id", status: "running", done: make(chan struct{})}, ctrl: ctrl}
		env.rt.sessions = append(env.rt.sessions, s.mockSession)
		return s, nil
	}
	env.spawn(t, "a", "sub")
	env.cycle(t)

	ack := env.control(t, ControlCommand{Action: "agent-steer", OrderID: "42", AgentID: "a", Prompt: "use the new API"})
	if ack.Status != "ok" {
		t.Fatalf("steer: %s", ack.Message)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ctrl.mu.Lock()
		sent := ctrl.lastSentMessage
		ctrl.mu.Unlock()
		if sent == "use the new API" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("steer never reached the session (last message %q)", sent)
		}
		time.Sleep(10 * time.Millisecond)
	}

	ack = env.control(t, ControlCommand{Action: "agent-report", OrderID: "42", AgentID: "a", ReportPath: "/state/orders/42/a/report.md", Blocked: true})
	if ack.Status != "ok" {
		t.Fatalf("report: %s", ack.Message)
	}
	agent := env.agent(t, "a")
	if agent.ReportPath != "/state/orders/42/a/report.md" || agent.Status != state.AgentBlocked {
		t.Fatalf("agent = %+v, want the report registered and blocked", agent)
	}

	for _, cmd := range []ControlCommand{
		{Action: "agent-steer", OrderID: "42", AgentID: "ghost", Prompt: "x"},
		{Action: "agent-steer", OrderID: "42", AgentID: "a"},
		{Action: "agent-stop", OrderID: "99", AgentID: "a"},
	} {
		if ack := env.control(t, cmd); ack.Status != "error" {
			t.Errorf("%s %s/%s with prompt %q: ack %+v, want an error", cmd.Action, cmd.OrderID, cmd.AgentID, cmd.Prompt, ack)
		}
	}
}

// TestMergeControlMergesTheSubBranch merges an agent's sub-branch into the
// order branch in the order worktree, a real git repository here, and
// reports a conflict with its files.
func TestMergeControlMergesTheSubBranch(t *testing.T) {
	env := newAgentEnv(t)
	env.spawn(t, "a", "sub")
	env.spawn(t, "b", "sub")
	orderBranch := env.loop.canonical.Orders["42"].Delivery.Branch

	repo := env.loop.worktreePath(orderWorktreeName("42"))
	gitIn(t, repo, "init", "-q", "-b", orderBranch)
	writeFileIn(t, repo, "README.md", "# order\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")
	for _, sub := range []struct{ branch, file, content string }{
		{orderBranch + "--a", "zoom.swift", "let zoom = 2\n"},
		{orderBranch + "--b", "README.md", "# agent b\n"},
	} {
		gitIn(t, repo, "checkout", "-q", "-b", sub.branch, orderBranch)
		writeFileIn(t, repo, sub.file, sub.content)
		gitIn(t, repo, "add", ".")
		gitIn(t, repo, "commit", "-q", "-m", "work")
	}
	gitIn(t, repo, "checkout", "-q", orderBranch)
	writeFileIn(t, repo, "README.md", "# order changed\n")
	gitIn(t, repo, "commit", "-q", "-am", "order change")

	ack := env.control(t, ControlCommand{Action: "agent-merge", OrderID: "42", AgentID: "a"})
	var outcome worktree.MergeOutcome
	if ack.Status != "ok" || json.Unmarshal(ack.Result, &outcome) != nil || outcome.Head == "" {
		t.Fatalf("merge a: %+v", ack)
	}
	if _, err := os.Stat(filepath.Join(repo, "zoom.swift")); err != nil {
		t.Fatalf("merged file missing: %v", err)
	}
	// The merge commit is named after the agent's commit, not the agent,
	// and passes the commit rules polaris enforce commits applies.
	out, err := exec.Command("git", "-C", repo, "log", "-1", "--format=%B").Output()
	if message := strings.TrimSpace(string(out)); err != nil || message != "chore: work" || commitmsg.Check(message) != nil {
		t.Fatalf("merge commit message = %q, %v (%v), want \"chore: work\"", message, err, commitmsg.Check(message))
	}

	ack = env.control(t, ControlCommand{Action: "agent-merge", OrderID: "42", AgentID: "b"})
	outcome = worktree.MergeOutcome{}
	if ack.Status != "error" || !strings.Contains(ack.Message, "conflict") ||
		json.Unmarshal(ack.Result, &outcome) != nil || len(outcome.Conflicts) != 1 || outcome.Conflicts[0] != "README.md" {
		t.Fatalf("merge b: %+v, want a conflict on README.md", ack)
	}

	env.spawn(t, "c", "order")
	if ack := env.control(t, ControlCommand{Action: "agent-merge", OrderID: "42", AgentID: "c"}); ack.Status != "error" || !strings.Contains(ack.Message, "no sub-branch") {
		t.Fatalf("merge of an order-branch agent: %+v, want refused", ack)
	}
}

// newOrderWorktreeEnvAt is a fresh loop, as after a restart, on a project
// another loop ran: it reads that loop's canonical state.
func newOrderWorktreeEnvAt(t *testing.T, projectDir string) orderWorktreeEnv {
	t.Helper()
	rt := newMockRuntime()
	wt := &fakeWorktree{}
	runtimeDir := paths.New(projectDir).State
	l := New(projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   wt,
		Tracker:    &fakeTracker{},
		Mise:       &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{{Key: "1", Title: "test", State: tracker.IssueTodo}}}},
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        time.Now,
		OrdersFile: filepath.Join(runtimeDir, "orders.json"),
	})
	return orderWorktreeEnv{loop: l, rt: rt, wt: wt}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFileIn(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
