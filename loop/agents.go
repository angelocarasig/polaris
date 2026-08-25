package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/worktree"
)

// agentRunner holds the sessions the loop runs for orders' role agents. The
// loop owns each session's handle, to steer, stop and watch it; canonical
// state owns everything else.
type agentRunner struct {
	handles map[state.AgentRef]*agentHandle
	// wake starts a cycle when an agent session ends; nil outside Run.
	wake chan<- struct{}
}

type agentHandle struct {
	session  loopruntime.SessionHandle
	worktree string
	// stopping is set once the loop asked the session to stop because its
	// agent is no longer live.
	stopping bool
}

// errNoAgentSession is returned when an agent has no session the loop runs.
var errNoAgentSession = errors.New("has no running session")

// runAgents keeps the agents' sessions in step with canonical state: it
// records sessions that ended, stops sessions whose agent is no longer live
// (stopped, or its order ended), and starts the sessions of queued agents.
// Queued agents are read from canonical state each cycle, so an agent
// queued just before a crash is started after the restart.
func (l *Loop) runAgents(ctx context.Context) error {
	changed := false
	for ref, handle := range l.agents.handles {
		select {
		case <-handle.session.Done():
		default:
			continue
		}
		delete(l.agents.handles, ref)
		if err := l.recordAgentExit(ref, handle.session); err != nil {
			return err
		}
		changed = true
	}

	for ref, handle := range l.agents.handles {
		agent, ok := l.canonicalAgent(ref)
		if (ok && agent.Status.IsLive()) || handle.stopping {
			continue
		}
		handle.stopping = true
		if err := handle.session.Terminate(); err != nil {
			l.logger.Warn("stop agent session failed", "order", ref.OrderID, "agent", ref.AgentID, "session", handle.session.ID(), "error", err)
		}
	}

	if l.state == StateRunning || l.state == StateIdle {
		for _, ref := range l.queuedAgents() {
			if err := l.startAgent(ctx, ref); err != nil {
				return err
			}
			changed = true
		}
	}
	if changed {
		return l.writeProjectionState()
	}
	return nil
}

// recordAgentExit records how an agent's session ended. An agent that was
// stopped meanwhile ignores it.
func (l *Loop) recordAgentExit(ref state.AgentRef, session loopruntime.SessionHandle) error {
	outcome := session.Outcome()
	if outcome.Status == loopruntime.StatusCompleted {
		return l.emitOrderEvent(ingest.EventAgentFinished, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID})
	}
	reason := fmt.Sprintf("session %s ended %s", session.ID(), outcome.Status)
	if outcome.Reason != "" {
		reason += ": " + outcome.Reason
	}
	return l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID, Error: reason})
}

// queuedAgents lists the queued agents with no session, in order ID then
// request order.
func (l *Loop) queuedAgents() []state.AgentRef {
	orderIDs := make([]string, 0, len(l.canonical.Orders))
	for id := range l.canonical.Orders {
		orderIDs = append(orderIDs, id)
	}
	sort.Strings(orderIDs)
	var refs []state.AgentRef
	for _, orderID := range orderIDs {
		for _, agent := range l.canonical.Orders[orderID].Agents {
			ref := state.AgentRef{OrderID: orderID, AgentID: agent.ID}
			if _, running := l.agents.handles[ref]; agent.Status == state.AgentQueued && !running {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// startAgent prepares a queued agent's worktree and starts its session.
// Either failing fails the agent with the reason, for the driver to see.
func (l *Loop) startAgent(ctx context.Context, ref state.AgentRef) error {
	order := l.canonical.Orders[ref.OrderID]
	agent, _ := l.canonicalAgent(ref)
	name, err := l.prepareAgentWorktree(order, agent)
	if err == nil {
		var session loopruntime.SessionHandle
		session, _, err = l.dispatchSession(ctx, l.agentDispatchRequest(order, agent, name))
		if err == nil {
			l.agents.handles[ref] = &agentHandle{session: session, worktree: name}
			l.wakeWhenDone(session)
			l.logger.Info("agent started", "order", ref.OrderID, "agent", ref.AgentID, "session", session.ID(), "worktree", name)
			return l.emitOrderEvent(ingest.EventAgentStarted, reducer.AgentEventPayload{
				OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: session.ID(), Worktree: name,
			})
		}
	}
	l.logger.Warn("agent start failed", "order", ref.OrderID, "agent", ref.AgentID, "error", err)
	return l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
		OrderID: ref.OrderID, AgentID: ref.AgentID, Error: "start: " + err.Error(),
	})
}

// prepareAgentWorktree returns the worktree an agent runs in. An agent on
// the order branch shares the order's worktree; one on a sub-branch gets a
// worktree of its own on that branch, started from the order branch.
func (l *Loop) prepareAgentWorktree(order state.OrderNode, agent state.AgentNode) (string, error) {
	orderWorktree := orderWorktreeName(order.OrderID)
	orderBranch := ""
	if order.Delivery != nil {
		orderBranch = order.Delivery.Branch
	}
	if agent.Branch == "" || agent.Branch == orderBranch {
		if orderBranch == "" {
			return "", fmt.Errorf("order %s has no branch yet; its driver starts it", order.OrderID)
		}
		if _, err := l.ensureWorktree(orderWorktree, orderBranch); err != nil {
			return "", fmt.Errorf("prepare order worktree %s: %w", orderWorktree, err)
		}
		return orderWorktree, nil
	}
	name := orderWorktree + "--" + agent.ID
	if _, err := os.Stat(l.worktreePath(name)); err == nil {
		return name, nil
	}
	if err := l.deps.Worktree.Create(name, worktree.CreateOpts{Branch: agent.Branch, From: orderBranch}); err != nil && !isWorktreeAlreadyExistsError(err) {
		return "", fmt.Errorf("create worktree %s on %s: %w", name, agent.Branch, err)
	}
	return name, nil
}

// agentDispatchRequest is the session request for an agent: its skill and
// model, in its worktree, told to read its brief. Its prompt carries no
// order tag, so crash recovery never mistakes it for its order's stage.
func (l *Loop) agentDispatchRequest(order state.OrderNode, agent state.AgentNode, worktreeName string) loopruntime.DispatchRequest {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "You are the %s agent %s of order %s", agent.Role, agent.ID, order.OrderID)
	if title := strings.TrimSpace(order.Title); title != "" {
		fmt.Fprintf(&prompt, " (%s)", title)
	}
	prompt.WriteString(".\n")
	if agent.BriefPath != "" {
		fmt.Fprintf(&prompt, "Read your brief at %s before anything else.\n", agent.BriefPath)
	}
	if agent.Goal != "" {
		fmt.Fprintf(&prompt, "Your goal: %s\n", agent.Goal)
	}
	prompt.WriteString("When you finish, register your report with `polaris agent report --summary <file>`.")

	env := map[string]string{
		"POLARIS_PROJECT_DIR": l.projectDir,
		"POLARIS_ORDER_ID":    order.OrderID,
		"POLARIS_AGENT_ID":    agent.ID,
		"POLARIS_ROLE":        agent.Role,
		"POLARIS_BRIEF":       agent.BriefPath,
		"POLARIS_TASK_KEY":    agent.Skill,
	}
	if agent.AllowMarkdown {
		env["POLARIS_ALLOW_MD"] = "1"
	}
	if skillType, ok := l.registry.ByKey(agent.Skill); ok && skillType.SkillPath != "" {
		env["POLARIS_SKILL_DIR"] = skillType.SkillPath
	}
	if l.deps.GitHub != nil {
		if repo := strings.TrimSpace(l.deps.GitHub.Repository()); repo != "" {
			env["GH_REPO"] = repo
		}
	}
	provider := strings.TrimSpace(l.config.Routing.Defaults.Provider)
	if provider == "" {
		provider = "claude"
	}
	return loopruntime.DispatchRequest{
		Name:           orderWorktreeName(order.OrderID) + "-" + agent.ID,
		Prompt:         prompt.String(),
		Provider:       provider,
		Model:          agent.Model,
		Skill:          agent.Skill,
		ReasoningLevel: agent.Effort,
		WorktreePath:   l.worktreePath(worktreeName),
		TaskKey:        agent.Skill,
		Runtime:        "process",
		DisplayName:    agent.ID,
		Title:          order.Title,
		EnvVars:        env,
	}
}

// wakeWhenDone starts a cycle when session ends, so its end is recorded
// without waiting for the next poll.
func (l *Loop) wakeWhenDone(session loopruntime.SessionHandle) {
	wake := l.agents.wake
	if wake == nil {
		return
	}
	go func() {
		<-session.Done()
		enqueueRuntimeCycle(wake)
	}()
}

// failAgentsLeftByARestart fails every agent canonical state shows running
// or blocked when the loop starts: its session belonged to the loop that
// stopped, which no longer watches it. A session still alive is stopped,
// verified by its recorded identity. The driver requests the agent again.
func (l *Loop) failAgentsLeftByARestart() error {
	for orderID, order := range l.canonical.Orders {
		for _, agent := range order.Agents {
			if agent.Status != state.AgentRunning && agent.Status != state.AgentBlocked {
				continue
			}
			if _, tracked := l.agents.handles[state.AgentRef{OrderID: orderID, AgentID: agent.ID}]; tracked {
				continue
			}
			if agent.SessionID != "" {
				monitor.TerminateSession(l.runtimeDir, agent.SessionID)
			}
			if err := l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
				OrderID: orderID, AgentID: agent.ID, Error: "a restart of polaris ended the agent's session; request it again",
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *Loop) canonicalAgent(ref state.AgentRef) (state.AgentNode, bool) {
	for _, agent := range l.canonical.Orders[ref.OrderID].Agents {
		if agent.ID == ref.AgentID {
			return agent, true
		}
	}
	return state.AgentNode{}, false
}

func (l *Loop) agentSessionIDs() []string {
	ids := make([]string, 0, len(l.agents.handles))
	for _, handle := range l.agents.handles {
		ids = append(ids, handle.session.ID())
	}
	return ids
}

func (l *Loop) agentSessions() []loopruntime.SessionHandle {
	sessions := make([]loopruntime.SessionHandle, 0, len(l.agents.handles))
	for _, handle := range l.agents.handles {
		sessions = append(sessions, handle.session)
	}
	return sessions
}

// dispatchResultControl applies the control commands that answer with a
// result: agent-* and sim-*. ok is false for any other action. The result
// is the command's answer for the ack.
func (l *Loop) dispatchResultControl(ctx context.Context, cmd ControlCommand) (result any, ok bool, err error) {
	switch cmd.Action {
	case "sim-acquire":
		result, err = l.controlSimAcquire(cmd)
	case "sim-release":
		result, err = l.controlSimRelease(cmd)
	case "agent-spawn":
		result, err = l.controlAgentSpawn(cmd)
	case "agent-steer":
		err = l.controlAgentSteer(cmd)
	case "agent-stop":
		err = l.controlAgentStop(cmd)
	case "agent-report":
		err = l.controlAgentReport(cmd)
	case "agent-merge":
		result, err = l.controlAgentMerge(ctx, cmd)
	default:
		return nil, false, nil
	}
	return result, true, err
}

// controlAgentSpawn requests an agent. Without an ID it gets the first free
// <role>-<n>.
func (l *Loop) controlAgentSpawn(cmd ControlCommand) (any, error) {
	order, err := l.liveOrderForAgents(cmd.OrderID)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(cmd.AgentID)
	if id == "" {
		id = nextAgentID(order, cmd.Role)
	}
	if err := l.emitOrderEvent(ingest.EventAgentRequested, reducer.AgentRequestedPayload{
		OrderID: order.OrderID, AgentID: id, Role: cmd.Role, Skill: cmd.Skill, Model: cmd.Model, Effort: cmd.Effort,
		Branch: cmd.Branch, BriefPath: cmd.BriefPath, Goal: cmd.Goal, AllowMarkdown: cmd.AllowMarkdown,
	}); err != nil {
		return nil, err
	}
	if err := l.writeProjectionState(); err != nil {
		return nil, err
	}
	agent, _ := l.canonicalAgent(state.AgentRef{OrderID: order.OrderID, AgentID: id})
	return map[string]string{"order_id": order.OrderID, "agent_id": id, "status": string(agent.Status)}, nil
}

func nextAgentID(order state.OrderNode, role string) string {
	base := strings.ToLower(strings.TrimSpace(role))
	if base == "" {
		base = "agent"
	}
	taken := map[string]bool{}
	for _, agent := range order.Agents {
		taken[agent.ID] = true
	}
	for n := 1; ; n++ {
		if id := fmt.Sprintf("%s-%d", base, n); !taken[id] {
			return id
		}
	}
}

// controlAgentSteer sends the prompt into the agent's running session.
func (l *Loop) controlAgentSteer(cmd ControlCommand) error {
	prompt := strings.TrimSpace(cmd.Prompt)
	if prompt == "" {
		return errors.New("agent-steer has no message")
	}
	ref, _, err := l.liveAgent(cmd)
	if err != nil {
		return err
	}
	handle, running := l.agents.handles[ref]
	if !running || handle.stopping {
		return fmt.Errorf("agent %s %w", ref.AgentID, errNoAgentSession)
	}
	controller := handle.session.Controller()
	if !controller.Steerable() {
		return fmt.Errorf("agent %s's session cannot be steered", ref.AgentID)
	}
	l.recordSteerPrompt(handle.session.ID(), prompt)
	go l.steerLive(handle.session.ID(), controller, prompt)
	if err := l.emitOrderEvent(ingest.EventAgentSteered, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlAgentStop stops a live agent. Its session is stopped by the next
// runAgents, which stops every session whose agent is no longer live.
func (l *Loop) controlAgentStop(cmd ControlCommand) error {
	ref, _, err := l.liveAgent(cmd)
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(cmd.Prompt)
	if reason == "" {
		reason = "stopped by the driver"
	}
	if err := l.emitOrderEvent(ingest.EventAgentStopped, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID, Reason: reason}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlAgentReport registers a running agent's report.
func (l *Loop) controlAgentReport(cmd ControlCommand) error {
	path := strings.TrimSpace(cmd.ReportPath)
	if path == "" {
		return errors.New("agent-report has no report path")
	}
	ref, agent, err := l.liveAgent(cmd)
	if err != nil {
		return err
	}
	if agent.Status == state.AgentQueued {
		return fmt.Errorf("agent %s has not started", ref.AgentID)
	}
	if err := l.emitOrderEvent(ingest.EventAgentReported, reducer.AgentEventPayload{
		OrderID: ref.OrderID, AgentID: ref.AgentID, ReportPath: path, Blocked: cmd.Blocked,
	}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// controlAgentMerge merges an agent's sub-branch into its order branch, in
// the order worktree. A conflict is an error whose result names the
// conflicting files, so the driver can start a resolve.
func (l *Loop) controlAgentMerge(ctx context.Context, cmd ControlCommand) (any, error) {
	order, err := l.liveOrderForAgents(cmd.OrderID)
	if err != nil {
		return nil, err
	}
	ref := state.AgentRef{OrderID: order.OrderID, AgentID: strings.TrimSpace(cmd.AgentID)}
	agent, ok := l.canonicalAgent(ref)
	if !ok {
		return nil, fmt.Errorf("agent %q not found in order %s", ref.AgentID, order.OrderID)
	}
	orderBranch := ""
	if order.Delivery != nil {
		orderBranch = order.Delivery.Branch
	}
	if agent.Branch == "" || agent.Branch == orderBranch {
		return nil, fmt.Errorf("agent %s works on the order branch and has no sub-branch to merge", agent.ID)
	}
	path := l.worktreePath(orderWorktreeName(order.OrderID))
	outcome, err := worktree.MergeBranch(ctx, path, agent.Branch, "merge "+agent.Branch)
	var conflict *worktree.MergeConflictError
	if errors.As(err, &conflict) {
		return outcome, fmt.Errorf("merge conflict merging %s into %s in %s; resolve it, then merge again", agent.Branch, orderBranch, strings.Join(outcome.Conflicts, ", "))
	}
	if err != nil {
		return nil, err
	}
	return outcome, nil
}

// liveOrderForAgents returns the order a command names, which must still be
// open.
func (l *Loop) liveOrderForAgents(orderID string) (state.OrderNode, error) {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return state.OrderNode{}, err
	}
	orderID = strings.TrimSpace(orderID)
	order, ok := l.canonical.Orders[orderID]
	if !ok {
		return state.OrderNode{}, fmt.Errorf("order %q not found", orderID)
	}
	if order.Status.IsTerminal() {
		return state.OrderNode{}, fmt.Errorf("order %q is %s", orderID, order.Status)
	}
	return order, nil
}

// liveAgent returns the live agent a command names.
func (l *Loop) liveAgent(cmd ControlCommand) (state.AgentRef, state.AgentNode, error) {
	order, err := l.liveOrderForAgents(cmd.OrderID)
	if err != nil {
		return state.AgentRef{}, state.AgentNode{}, err
	}
	ref := state.AgentRef{OrderID: order.OrderID, AgentID: strings.TrimSpace(cmd.AgentID)}
	agent, ok := l.canonicalAgent(ref)
	if !ok {
		return ref, state.AgentNode{}, fmt.Errorf("agent %q not found in order %s", ref.AgentID, order.OrderID)
	}
	if !agent.Status.IsLive() {
		return ref, agent, fmt.Errorf("agent %s is %s", agent.ID, agent.Status)
	}
	return ref, agent, nil
}

// encodeControlResult is a command result as ack JSON.
func encodeControlResult(result any) json.RawMessage {
	if result == nil {
		return nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil
	}
	return data
}
