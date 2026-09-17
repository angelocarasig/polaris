package loop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/shellx"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/worktree"
)

// agentStopGrace is how long a stopped agent session has to exit before it
// is killed.
const agentStopGrace = 30 * time.Second

// agentRunner holds the sessions the loop runs for orders' role agents. The
// loop owns each session's handle, to steer, stop and watch it; canonical
// state owns everything else.
type agentRunner struct {
	// handles holds each agent's current session: the one canonical state
	// names.
	handles map[state.AgentRef]*agentHandle
	// retiring holds sessions being stopped, by session ID: their agent
	// stopped, ended with its order, or was requested again.
	retiring map[string]*retiringSession
	// keptDirty are the warnings about agent worktrees an ended order kept
	// for their uncommitted changes, by worktree name.
	keptDirty map[string]string
	// orphans are sessions of an earlier loop being stopped, by session ID,
	// with when they were asked to stop. They are signalled only through
	// their recorded identity.
	orphans map[string]time.Time
	// resumeLater holds agents whose session ended without a report while
	// the loop could start no session (paused, draining or stopping), with
	// that ended session. They are resumed once it runs again.
	resumeLater map[state.AgentRef]*agentHandle
	// wake starts a cycle when an agent session ends; nil outside Run.
	wake chan<- struct{}
}

type agentHandle struct {
	session  loopruntime.SessionHandle
	worktree string
	// writer is whether the agent's role may change its branch.
	writer bool
}

type retiringSession struct {
	session  loopruntime.SessionHandle
	worktree string
	writer   bool
	stopAt   time.Time
	killSent bool
}

// errNoAgentSession is returned when an agent has no session the loop runs.
var errNoAgentSession = errors.New("has no running session")

// runAgents keeps the agents' sessions in step with canonical state: it
// records sessions that ended, stops sessions that are no longer their
// agent's current one (the agent stopped, its order ended, or it was
// requested again), kills stopped sessions that outlive agentStopGrace, and
// starts the sessions of queued agents. Queued agents are read from
// canonical state each cycle, so an agent queued just before a crash is
// started after the restart.
func (l *Loop) runAgents(ctx context.Context) error {
	changed := false
	for ref, handle := range l.agents.handles {
		select {
		case <-handle.session.Done():
		default:
			continue
		}
		delete(l.agents.handles, ref)
		if err := l.handleAgentExit(ctx, ref, handle); err != nil {
			return err
		}
		changed = true
	}

	for ref, handle := range l.agents.handles {
		if agent, ok := l.canonicalAgent(ref); ok && agent.Status.IsLive() && agent.SessionID == handle.session.ID() {
			continue
		}
		delete(l.agents.handles, ref)
		l.retireAgentSession(handle)
	}
	l.reapStoppedAgentSessions()
	l.removeFinishedAgentWorktrees()

	if l.canStartAgents(ctx) {
		for ref, handle := range l.agents.resumeLater {
			delete(l.agents.resumeLater, ref)
			if err := l.handleAgentExit(ctx, ref, handle); err != nil {
				return err
			}
			changed = true
		}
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

// canStartAgents reports whether the loop may start agent sessions now: it
// is running or idle, not paused, draining or stopping.
func (l *Loop) canStartAgents(ctx context.Context) bool {
	return ctx.Err() == nil && (l.state == StateRunning || l.state == StateIdle)
}

// retireAgentSession stops a session that is no longer its agent's
// current one. Its end is not recorded: the agent has moved on.
func (l *Loop) retireAgentSession(handle *agentHandle) {
	session := handle.session
	l.agents.retiring[session.ID()] = &retiringSession{session: session, worktree: handle.worktree, writer: handle.writer, stopAt: l.deps.Now()}
	if err := session.Terminate(); err != nil {
		l.logger.Warn("stop agent session failed", "session", session.ID(), "error", err)
	}
}

// removeFinishedAgentWorktrees removes the sub-branch worktrees of agents
// that have ended and run no session: once the agent's branch is merged
// into the order branch, deleting the merged branch too; or once the order
// has ended, keeping the branch, which may hold work nobody merged.
func (l *Loop) removeFinishedAgentWorktrees() {
	busy := map[string]bool{}
	for _, handle := range l.agents.handles {
		busy[handle.worktree] = true
	}
	for _, r := range l.agents.retiring {
		busy[r.worktree] = true
	}
	for orderID, order := range l.canonical.Orders {
		orderWorktree := orderWorktreeName(orderID)
		orderBranch := ""
		if order.Delivery != nil {
			orderBranch = order.Delivery.Branch
		}
		for _, agent := range order.Agents {
			name := orderWorktree + "--" + agent.ID
			if agent.Branch == "" || agent.Branch == orderBranch || agent.Status.IsLive() || busy[name] {
				continue
			}
			if _, err := os.Stat(l.worktreePath(name)); err != nil {
				delete(l.agents.keptDirty, name)
				continue
			}
			// Uncommitted work is never thrown away: the worktree stays until
			// someone commits or removes it. Once its order has ended nobody
			// will, so the order's log and the warnings say so.
			if dirty, err := l.deps.Worktree.Status(name); err != nil || len(dirty) > 0 {
				l.logger.Warn("agent worktree kept: it has uncommitted changes", "order", orderID, "agent", agent.ID, "worktree", name, "changes", dirty, "error", err)
				if order.Status.IsTerminal() {
					l.noteKeptWorktree(orderID, agent.ID, name, dirty)
				}
				continue
			}
			opts := worktree.CleanupOpts{KeepBranch: true}
			if !order.Status.IsTerminal() {
				if own, merged := l.subBranchWork(orderWorktree, name, agent); !own || !merged {
					continue
				}
				// Merged into the order branch, though not into main, which
				// Cleanup checks without Force.
				opts = worktree.CleanupOpts{Force: true}
			}
			if err := l.deps.Worktree.Cleanup(name, opts); err != nil {
				l.logger.Warn("remove agent worktree failed", "order", orderID, "agent", agent.ID, "worktree", name, "error", err)
				continue
			}
			delete(l.agents.keptDirty, name)
			l.logger.Info("agent worktree removed", "order", orderID, "agent", agent.ID, "worktree", name, "branch_kept", opts.KeepBranch)
		}
	}
}

// noteKeptWorktree records, once, that an ended order keeps an agent's
// worktree because it has uncommitted changes: a line in the order's log,
// and a warning until the worktree is gone.
func (l *Loop) noteKeptWorktree(orderID, agentID, name string, dirty []string) {
	if _, noted := l.agents.keptDirty[name]; noted {
		return
	}
	path := l.worktreePath(name)
	l.agents.keptDirty[name] = fmt.Sprintf("order %s ended, but agent %s's worktree %s has uncommitted changes; commit or remove them, and Polaris removes the worktree", orderID, agentID, path)
	line := fmt.Sprintf("- %s polaris: kept agent %s's worktree %s: it has uncommitted changes (%s). Commit or remove them, and Polaris removes the worktree.\n",
		l.deps.Now().UTC().Format(time.RFC3339), agentID, path, strings.Join(dirty, ", "))
	if err := appendFile(agentwatch.LogPath(l.runtimeDir, orderID), line); err != nil {
		l.logger.Warn("append to order log failed", "order", orderID, "error", err)
	}
}

// keptWorktreeWarnings are the warnings about kept agent worktrees, sorted.
func (l *Loop) keptWorktreeWarnings() []string {
	warnings := make([]string, 0, len(l.agents.keptDirty))
	for _, w := range l.agents.keptDirty {
		warnings = append(warnings, w)
	}
	sort.Strings(warnings)
	return warnings
}

// appendFile adds text to the end of the file at path, creating it and its
// directory when missing.
func appendFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// subBranchWork reads an agent's sub-branch: whether it holds commits of
// its own, past the commit it started from, and whether the order branch
// holds them all. A head that cannot be read counts as no commits: a
// worktree that is gone was removed once its branch merged or was
// discarded. An order head or ancestry that cannot be read counts as not
// merged. A branch with no commits is not merged, though the order branch
// holds its start.
func (l *Loop) subBranchWork(orderWorktree, agentWorktree string, agent state.AgentNode) (own, merged bool) {
	head, err := l.deps.Worktree.Head(agentWorktree)
	if err != nil || agent.BaseSHA == "" || head == agent.BaseSHA {
		return false, false
	}
	orderHead, err := l.deps.Worktree.Head(orderWorktree)
	if err != nil {
		return true, false
	}
	merged, err = l.deps.Worktree.IsAncestor(orderWorktree, head, orderHead)
	return true, err == nil && merged
}

// reapStoppedAgentSessions forgets stopped sessions that exited, and kills
// those still running agentStopGrace after they were asked to stop:
// retired sessions through their handle, an earlier loop's orphans through
// their recorded identity.
func (l *Loop) reapStoppedAgentSessions() {
	now := l.deps.Now()
	for id, r := range l.agents.retiring {
		select {
		case <-r.session.Done():
			delete(l.agents.retiring, id)
			continue
		default:
		}
		if !r.killSent && now.Sub(r.stopAt) >= agentStopGrace {
			r.killSent = true
			l.logger.Warn("agent session ignored stop; killing it", "session", id)
			if err := r.session.ForceKill(); err != nil {
				l.logger.Warn("kill agent session failed", "session", id, "error", err)
			}
		}
	}
	for id, stopAt := range l.agents.orphans {
		if !monitor.SessionAlive(l.runtimeDir, id) {
			delete(l.agents.orphans, id)
			continue
		}
		if now.Sub(stopAt) >= agentStopGrace {
			l.logger.Warn("orphan agent session ignored stop; killing it", "session", id)
			monitor.ForceKillSession(l.runtimeDir, id)
			delete(l.agents.orphans, id)
		}
	}
}

// stopOrphanSession asks an earlier loop's session to stop, through its
// recorded identity, and has reapStoppedAgentSessions kill it if it lingers.
func (l *Loop) stopOrphanSession(sessionID string) {
	if !monitor.SessionAlive(l.runtimeDir, sessionID) {
		return
	}
	if _, stopping := l.agents.orphans[sessionID]; stopping {
		return
	}
	l.logger.Warn("stopping an agent session left by an earlier loop", "session", sessionID)
	monitor.TerminateSession(l.runtimeDir, sessionID)
	l.agents.orphans[sessionID] = l.deps.Now()
}

// stopUnrecordedLaunches stops the live sessions an earlier loop started
// under sessionName but never recorded: a crash between starting a session
// and agent_started leaves one running. They are found by the session ID's
// prefix, which the runtime derives from the name, and signalled only
// through their recorded identity. It reports whether any is still alive.
func (l *Loop) stopUnrecordedLaunches(sessionName string) bool {
	entries, err := os.ReadDir(filepath.Join(l.runtimeDir, "sessions"))
	if err != nil {
		return false
	}
	prefix := shellx.SanitizeToken(sessionName, "cook") + "-"
	tracked := map[string]bool{}
	for _, id := range l.liveSessionIDs() {
		tracked[id] = true
	}
	alive := false
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(id, prefix) || tracked[id] || !monitor.SessionAlive(l.runtimeDir, id) {
			continue
		}
		l.stopOrphanSession(id)
		alive = true
	}
	return alive
}

// maxAgentResumes is how many times an agent whose session ends without a
// report is resumed before it fails.
const maxAgentResumes = 3

// handleAgentExit deals with the end of an agent's current session. An
// agent is done only once it has reported: a session that ended cleanly
// without a report is resumed, up to maxAgentResumes times, and then fails
// the agent. A crashed session fails it at once. While the loop can start
// no session, the resume waits in resumeLater.
func (l *Loop) handleAgentExit(ctx context.Context, ref state.AgentRef, handle *agentHandle) error {
	agent, ok := l.canonicalAgent(ref)
	unreported := ok && agent.Status.IsLive() && agent.SessionID == handle.session.ID() && agent.ReportPath == ""
	if !unreported || handle.session.Outcome().Status != loopruntime.StatusCompleted {
		return l.recordAgentExit(ref, handle.session)
	}
	if agent.Resumes >= maxAgentResumes {
		return l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
			OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: handle.session.ID(),
			Error: fmt.Sprintf("session ended without a report after %d resumes", agent.Resumes),
		})
	}
	if !l.canStartAgents(ctx) {
		l.waitToResume(ref, handle)
		return nil
	}
	return l.resumeAgent(ctx, ref, agent, handle)
}

// waitToResume leaves an agent to be resumed once the loop runs again.
func (l *Loop) waitToResume(ref state.AgentRef, handle *agentHandle) {
	l.agents.resumeLater[ref] = handle
	l.logger.Info("agent ended without a report; resuming it once the loop runs", "order", ref.OrderID, "agent", ref.AgentID, "state", l.state)
}

// resumeAgent starts a session that continues the agent's Claude
// conversation with a reminder that its goal is not met yet. When the
// ended session recorded no Claude session, the new one starts afresh with
// the agent's whole prompt and the reminder.
func (l *Loop) resumeAgent(ctx context.Context, ref state.AgentRef, agent state.AgentNode, handle *agentHandle) error {
	order := l.canonical.Orders[ref.OrderID]
	req := l.agentDispatchRequest(order, agent, handle.worktree)
	if claudeID, err := dispatcher.ClaudeSessionID(l.runtimeDir, handle.session.ID()); err == nil {
		req.ResumeSessionID = claudeID
		req.Prompt = agentwatch.GoalNotMet(agent.Goal, agent.Criteria)
	} else {
		l.logger.Warn("agent session has no claude session to resume; starting afresh", "order", ref.OrderID, "agent", ref.AgentID, "error", err)
		req.Prompt += "\n\n" + agentwatch.GoalNotMet(agent.Goal, agent.Criteria)
	}
	session, _, err := l.dispatchSession(ctx, req)
	if err != nil && ctx.Err() != nil {
		// The loop is stopping; that is no fault of the agent's.
		l.waitToResume(ref, handle)
		return nil
	}
	if err != nil {
		return l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
			OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: handle.session.ID(), Error: "resume: " + err.Error(),
		})
	}
	l.agents.handles[ref] = &agentHandle{session: session, worktree: handle.worktree, writer: handle.writer}
	l.wakeWhenDone(session)
	l.logger.Info("agent resumed", "order", ref.OrderID, "agent", ref.AgentID, "session", session.ID(), "resumes", agent.Resumes+1)
	return l.emitOrderEvent(ingest.EventAgentResumed, reducer.AgentEventPayload{
		OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: session.ID(), Reason: "exited without a report",
	})
}

// recordAgentExit records how an agent's session ended, naming the session
// so the reducer can tell it from a later one.
func (l *Loop) recordAgentExit(ref state.AgentRef, session loopruntime.SessionHandle) error {
	outcome := session.Outcome()
	payload := reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: session.ID()}
	if outcome.Status == loopruntime.StatusCompleted {
		return l.emitOrderEvent(ingest.EventAgentFinished, payload)
	}
	payload.Error = fmt.Sprintf("session %s ended %s", session.ID(), outcome.Status)
	if outcome.Reason != "" {
		payload.Error += ": " + outcome.Reason
	}
	return l.emitOrderEvent(ingest.EventAgentFailed, payload)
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
// Either failing fails the agent with the reason, for the driver to see. A
// session of this attempt that an earlier loop started but never recorded
// is stopped first, and the agent waits until it is gone.
func (l *Loop) startAgent(ctx context.Context, ref state.AgentRef) error {
	order := l.canonical.Orders[ref.OrderID]
	agent, _ := l.canonicalAgent(ref)
	if l.stopUnrecordedLaunches(agentSessionName(order.OrderID, agent)) {
		l.logger.Info("agent waits for an earlier launch to stop", "order", ref.OrderID, "agent", ref.AgentID)
		return nil
	}
	writer := state.WritesCode(agent.Role)
	if l.writerStillLeaving(order, agent, writer) {
		l.logger.Info("agent waits for a stopped writer to leave its worktree", "order", ref.OrderID, "agent", ref.AgentID)
		return nil
	}
	name, base, err := l.prepareAgentWorktree(order, agent)
	if err == nil {
		var session loopruntime.SessionHandle
		session, _, err = l.dispatchSession(ctx, l.reopenedRequest(agent, l.agentDispatchRequest(order, agent, name)))
		if err == nil {
			l.agents.handles[ref] = &agentHandle{session: session, worktree: name, writer: writer}
			l.wakeWhenDone(session)
			l.logger.Info("agent started", "order", ref.OrderID, "agent", ref.AgentID, "session", session.ID(), "worktree", name)
			return l.emitOrderEvent(ingest.EventAgentStarted, reducer.AgentEventPayload{
				OrderID: ref.OrderID, AgentID: ref.AgentID, SessionID: session.ID(), Worktree: name, BaseSHA: base,
			})
		}
	}
	if ctx.Err() != nil {
		// The loop is stopping; the agent stays queued for the next run.
		l.logger.Info("agent start interrupted by the loop stopping", "order", ref.OrderID, "agent", ref.AgentID, "error", err)
		return nil
	}
	l.logger.Warn("agent start failed", "order", ref.OrderID, "agent", ref.AgentID, "error", err)
	return l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
		OrderID: ref.OrderID, AgentID: ref.AgentID, Error: "start: " + err.Error(),
	})
}

// reopenedRequest makes req, a reopened agent's first session, resume the
// conversation of its last one with the message it was reopened with. When
// that session recorded no Claude session, the agent starts afresh with its
// whole prompt and the message. Any other agent's req is left as it is.
func (l *Loop) reopenedRequest(agent state.AgentNode, req loopruntime.DispatchRequest) loopruntime.DispatchRequest {
	if agent.ReopenPrompt == "" {
		return req
	}
	reopened := agentwatch.Reopened(agent.ReopenPrompt)
	claudeID, err := dispatcher.ClaudeSessionID(l.runtimeDir, agent.SessionID)
	if err != nil {
		l.logger.Warn("reopened agent's last session has no claude session to resume; starting afresh", "agent", agent.ID, "error", err)
		req.Prompt += "\n\n" + reopened
		return req
	}
	req.ResumeSessionID = claudeID
	req.Prompt = reopened
	return req
}

// writerStillLeaving reports whether a writer agent would start in a
// worktree where a stopped writer's session still runs: one writer at a
// time, the one leaving included.
func (l *Loop) writerStillLeaving(order state.OrderNode, agent state.AgentNode, writer bool) bool {
	if !writer {
		return false
	}
	target := orderWorktreeName(order.OrderID)
	if order.Delivery == nil || agent.Branch != order.Delivery.Branch {
		target += "--" + agent.ID
	}
	for _, r := range l.agents.retiring {
		if r.writer && r.worktree == target {
			return true
		}
	}
	return false
}

// prepareAgentWorktree returns the worktree an agent runs in. An agent on
// the order branch shares the order's worktree; one on a sub-branch gets a
// worktree of its own on that branch, started from the order branch.
//
// It also returns the commit a sub-branch it creates starts from, so the
// agent's own commits can be told apart; "" when it created nothing.
func (l *Loop) prepareAgentWorktree(order state.OrderNode, agent state.AgentNode) (name, base string, err error) {
	orderWorktree := orderWorktreeName(order.OrderID)
	orderBranch := ""
	if order.Delivery != nil {
		orderBranch = order.Delivery.Branch
	}
	if agent.Branch == "" || agent.Branch == orderBranch {
		if orderBranch == "" {
			return "", "", fmt.Errorf("order %s has no branch yet; its driver starts it", order.OrderID)
		}
		if _, err := l.ensureWorktree(orderWorktree, orderBranch); err != nil {
			return "", "", fmt.Errorf("prepare order worktree %s: %w", orderWorktree, err)
		}
		return orderWorktree, "", nil
	}
	name = orderWorktree + "--" + agent.ID
	if _, err := os.Stat(l.worktreePath(name)); err == nil {
		return name, "", nil
	}
	if err := l.deps.Worktree.Create(name, worktree.CreateOpts{Branch: agent.Branch, From: orderBranch}); err != nil && !isWorktreeAlreadyExistsError(err) {
		return "", "", fmt.Errorf("create worktree %s on %s: %w", name, agent.Branch, err)
	}
	base, err = l.deps.Worktree.Head(name)
	if err != nil {
		return "", "", fmt.Errorf("read start of %s: %w", agent.Branch, err)
	}
	return name, base, nil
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
		fmt.Fprintf(&prompt, "\nYour goal: %s\n", agent.Goal)
	}
	prompt.WriteString(agentwatch.CriteriaList(agent.Criteria))
	prompt.WriteString("\nYou are done only when you have registered your report with `polaris agent report --summary <file>` " +
		"(with `--blocked` if you cannot go on without the driver). Ending without a report counts as not done.")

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
	if path, ok := l.registry.SkillPath(agent.Skill); ok && path != "" {
		env["POLARIS_SKILL_DIR"] = path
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
		Name:           agentSessionName(order.OrderID, agent),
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

// agentSessionName names the session of the agent's next attempt. The
// runtime builds the session ID from it, so it is the prefix of that ID:
// an attempt launched just before a crash, which never reached canonical
// state, can be found by it. It is at most 40 characters, so the runtime's
// 48-character sanitize never cuts the attempt off: the agent ID cut to 20
// characters, a short hash of the order and the whole agent ID, and the
// attempt.
func agentSessionName(orderID string, agent state.AgentNode) string {
	sum := sha256.Sum256([]byte(orderID + "/" + agent.ID))
	readable := strings.Trim(shellx.SanitizeToken(agent.ID, "agent"), "-")
	if len(readable) > 20 {
		readable = strings.Trim(readable[:20], "-")
	}
	return fmt.Sprintf("%s-%s-a%d", readable, hex.EncodeToString(sum[:4]), len(agent.Attempts))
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
// verified by its recorded identity, and killed if it outlives
// agentStopGrace. The driver requests the agent again.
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
				l.stopOrphanSession(agent.SessionID)
			}
			if err := l.emitOrderEvent(ingest.EventAgentFailed, reducer.AgentEventPayload{
				OrderID: orderID, AgentID: agent.ID, SessionID: agent.SessionID,
				Error: "a restart of polaris ended the agent's session; request it again",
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

// agentSessionIDs are the agent sessions the loop runs, the retiring ones
// included.
func (l *Loop) agentSessionIDs() []string {
	sessions := l.agentSessions()
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID())
	}
	return ids
}

func (l *Loop) agentSessions() []loopruntime.SessionHandle {
	sessions := make([]loopruntime.SessionHandle, 0, len(l.agents.handles)+len(l.agents.retiring))
	for _, handle := range l.agents.handles {
		sessions = append(sessions, handle.session)
	}
	for _, r := range l.agents.retiring {
		sessions = append(sessions, r.session)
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
	case "agent-discard":
		result, err = l.controlAgentDiscard(cmd)
	case "agent-watched":
		err = l.controlAgentWatched(cmd)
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
	if strings.TrimSpace(cmd.Goal) == "" {
		return nil, errors.New("agent-spawn has no goal; the brief needs one")
	}
	if _, ok := l.registry.SkillPath(strings.TrimSpace(cmd.Skill)); !ok {
		return nil, fmt.Errorf("skill %q is not installed; spawn the agent with a skill `polaris skills list` shows", strings.TrimSpace(cmd.Skill))
	}
	ref := state.AgentRef{OrderID: order.OrderID, AgentID: id}
	// A request for an agent that is live or done changes nothing, its
	// brief included.
	if existing, ok := l.canonicalAgent(ref); ok && existing.Status != state.AgentFailed && existing.Status != state.AgentStopped {
		return map[string]string{"order_id": order.OrderID, "agent_id": id, "status": string(existing.Status)}, nil
	}
	briefPath := agentwatch.BriefPath(l.runtimeDir, order.OrderID, id)
	if err := l.emitOrderEvent(ingest.EventAgentRequested, reducer.AgentRequestedPayload{
		OrderID: order.OrderID, AgentID: id, Role: cmd.Role, Skill: cmd.Skill, Model: cmd.Model, Effort: cmd.Effort,
		Branch: cmd.Branch, BriefPath: briefPath, Goal: cmd.Goal, Criteria: cmd.Criteria, AllowMarkdown: cmd.AllowMarkdown,
	}); err != nil {
		return nil, err
	}
	// The brief is written once the request is accepted, and before the
	// agent's session starts, later in this cycle.
	brief := agentwatch.RenderBrief(agentwatch.Brief{
		OrderID: order.OrderID, AgentID: id, Role: strings.TrimSpace(cmd.Role), Goal: cmd.Goal, Criteria: cmd.Criteria,
		Inputs: cmd.Inputs, Constraints: cmd.Constraints, Scope: cmd.Scope, ReportFormat: cmd.ReportFormat, Notes: cmd.Notes,
	})
	if err := filex.WriteFileAtomic(briefPath, []byte(brief)); err != nil {
		if stopErr := l.emitOrderEvent(ingest.EventAgentStopped, reducer.AgentEventPayload{
			OrderID: order.OrderID, AgentID: id, Reason: "brief not written: " + err.Error(),
		}); stopErr != nil {
			return nil, stopErr
		}
		return nil, fmt.Errorf("write brief for agent %s: %w", id, err)
	}
	if err := l.writeProjectionState(); err != nil {
		return nil, err
	}
	agent, _ := l.canonicalAgent(ref)
	return map[string]string{"order_id": order.OrderID, "agent_id": id, "status": string(agent.Status), "brief_path": briefPath}, nil
}

// nextAgentID is the first free <role>-<n>, with the role slugged to
// lowercase letters, digits and dashes so the ID fits branch and worktree
// names.
func nextAgentID(order state.OrderNode, role string) string {
	base := shellx.SanitizeToken(role, "agent")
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

// controlAgentSteer sends the prompt into the agent's running session. A
// finished agent is reopened with it instead: it is queued again, and its
// next session resumes its conversation with the prompt, on its branch.
func (l *Loop) controlAgentSteer(cmd ControlCommand) error {
	prompt := strings.TrimSpace(cmd.Prompt)
	if prompt == "" {
		return errors.New("agent-steer has no message")
	}
	if order, err := l.liveOrderForAgents(cmd.OrderID); err == nil {
		ref := state.AgentRef{OrderID: order.OrderID, AgentID: strings.TrimSpace(cmd.AgentID)}
		if agent, ok := l.canonicalAgent(ref); ok && agent.Status == state.AgentDone {
			if err := l.emitOrderEvent(ingest.EventAgentReopened, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID, Reason: prompt}); err != nil {
				return err
			}
			return l.writeProjectionState()
		}
	}
	ref, agent, err := l.liveAgent(cmd)
	if err != nil {
		return err
	}
	handle, running := l.agents.handles[ref]
	if !running || handle.session.ID() != agent.SessionID {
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

// controlAgentDiscard gives up a failed or stopped agent's sub-branch
// work: it removes the agent's worktree and deletes its branch, logs it in
// the order's log.md, and marks the agent discarded, so order ready no
// longer counts its commits. It refuses a live agent (stop it first), a
// done one (merge it), one on the order branch, one whose stopped session
// is still leaving its worktree, and a worktree with uncommitted changes
// unless cmd.Force.
func (l *Loop) controlAgentDiscard(cmd ControlCommand) (any, error) {
	order, err := l.liveOrderForAgents(cmd.OrderID)
	if err != nil {
		return nil, err
	}
	ref := state.AgentRef{OrderID: order.OrderID, AgentID: strings.TrimSpace(cmd.AgentID)}
	agent, ok := l.canonicalAgent(ref)
	if !ok {
		return nil, fmt.Errorf("agent %q not found in order %s", ref.AgentID, order.OrderID)
	}
	switch {
	case agent.Status.IsLive():
		return nil, fmt.Errorf("agent %s is %s; stop it first with polaris agent stop %s", agent.ID, agent.Status, agent.ID)
	case agent.Status == state.AgentDone:
		return nil, fmt.Errorf("agent %s is done; merge its work with polaris agent merge %s", agent.ID, agent.ID)
	case order.Delivery == nil || agent.Branch == "" || agent.Branch == order.Delivery.Branch || agent.Worktree == "":
		return nil, fmt.Errorf("agent %s works on the order branch and has no sub-branch to discard", agent.ID)
	}
	result := map[string]string{"agent_id": agent.ID, "worktree": agent.Worktree, "branch": agent.Branch}
	if agent.Discarded {
		return result, nil
	}
	for _, retiring := range l.agents.retiring {
		if retiring.worktree == agent.Worktree {
			return nil, fmt.Errorf("agent %s's session is still stopping in %s; discard it once it has ended", agent.ID, agent.Worktree)
		}
	}
	if _, err := os.Stat(l.worktreePath(agent.Worktree)); err == nil {
		dirty, err := l.deps.Worktree.Status(agent.Worktree)
		if err != nil {
			return nil, fmt.Errorf("read %s's changes: %w", agent.Worktree, err)
		}
		if len(dirty) > 0 && !cmd.Force {
			return nil, fmt.Errorf("agent %s's worktree %s has uncommitted changes (%s); discard with --force to drop them",
				agent.ID, agent.Worktree, strings.Join(dirty, ", "))
		}
		if err := l.deps.Worktree.Cleanup(agent.Worktree, worktree.CleanupOpts{Force: true, KeepBranch: true}); err != nil {
			return nil, fmt.Errorf("remove worktree %s: %w", agent.Worktree, err)
		}
	}
	if err := l.deps.Worktree.DeleteBranch(agent.Branch); err != nil {
		return nil, fmt.Errorf("delete branch %s: %w", agent.Branch, err)
	}
	if err := l.emitOrderEvent(ingest.EventAgentDiscarded, reducer.AgentEventPayload{OrderID: ref.OrderID, AgentID: ref.AgentID}); err != nil {
		return nil, err
	}
	line := fmt.Sprintf("- %s polaris: discarded %s (%s, %s): removed its worktree %s and its branch %s, unmerged.\n",
		l.deps.Now().UTC().Format(time.RFC3339), agent.ID, agent.Role, agent.Status, agent.Worktree, agent.Branch)
	if err := appendFile(agentwatch.LogPath(l.runtimeDir, order.OrderID), line); err != nil {
		l.logger.Warn("append to order log failed", "order", order.OrderID, "error", err)
	}
	return result, l.writeProjectionState()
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

// controlAgentWatched saves the token of the driver's last watch (Value)
// with the order's state, where the next watch reads it.
func (l *Loop) controlAgentWatched(cmd ControlCommand) error {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	orderID := strings.TrimSpace(cmd.OrderID)
	if _, ok := l.canonical.Orders[orderID]; !ok {
		return fmt.Errorf("order %q not found", orderID)
	}
	// A watching agent's token sits beside its brief: only an agent the
	// order has may name one.
	watcher := strings.TrimSpace(cmd.AgentID)
	if _, ok := l.canonicalAgent(state.AgentRef{OrderID: orderID, AgentID: watcher}); watcher != "" && !ok {
		return fmt.Errorf("agent %q not found in order %s", watcher, orderID)
	}
	data, err := agentwatch.EncodeSavedToken(cmd.Value)
	if err != nil {
		return err
	}
	return filex.WriteFileAtomic(agentwatch.TokenPath(l.runtimeDir, orderID, watcher), data)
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
