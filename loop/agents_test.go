package loop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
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
		Action: "agent-spawn", OrderID: "42", AgentID: id, Role: "student", Skill: "learn",
		Model: "claude-haiku-5-5", Effort: "low", BriefPath: "/state/orders/42/" + id + "/brief.md",
		Goal: "zoom works", Branch: branch,
	})
	if ack.Status != "ok" {
		t.Fatalf("spawn %s: %s", id, ack.Message)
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

func TestSpawnRunsAnAgentOnASubBranch(t *testing.T) {
	env := newAgentEnv(t)
	orderBranch := env.loop.canonical.Orders["42"].Delivery.Branch

	ack := env.control(t, ControlCommand{
		Action: "agent-spawn", OrderID: "42", Role: "student", Skill: "learn", Model: "claude-haiku-5-5",
		Effort: "low", BriefPath: "/state/brief.md", Branch: "sub", AllowMarkdown: true,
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

	env.cycle(t)
	call, session := env.agentCall(t, "student-1")
	worktreeName := orderWorktreeName("42") + "--student-1"
	if call.WorktreePath != env.loop.worktreePath(worktreeName) || call.Model != "claude-haiku-5-5" ||
		call.ReasoningLevel != "low" || call.Skill != "learn" || call.Runtime != "process" {
		t.Fatalf("dispatch = %+v", call)
	}
	for key, want := range map[string]string{
		"POLARIS_ORDER_ID": "42", "POLARIS_AGENT_ID": "student-1", "POLARIS_ROLE": "student",
		"POLARIS_BRIEF": "/state/brief.md", "POLARIS_ALLOW_MD": "1", "POLARIS_TASK_KEY": "learn",
	} {
		if got := call.EnvVars[key]; got != want {
			t.Errorf("env %s = %q, want %q", key, got, want)
		}
	}
	if !strings.Contains(call.Prompt, "/state/brief.md") || strings.Contains(call.Prompt, "[order:") {
		t.Fatalf("prompt = %q, want the brief named and no order tag", call.Prompt)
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
		"order_id": "42", "agent_id": "a", "role": "student", "skill": "learn", "model": "claude-haiku-5-5", "branch": "sub",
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
