package loop

import (
	"context"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// reattachSessions follows again, at startup, the sessions canonical state
// says an earlier loop was running, where they outlived it: each runs under
// a session host. A running stage's session becomes its order's active cook
// again, keeping its stage attempt; a running agent's becomes its handle;
// a driver kept open for review becomes its order's review driver.
// A session that finished while the loop was down completes through the
// normal path once its output is read. Sessions with no host left are left
// to the rest of reconcile, as before.
func (l *Loop) reattachSessions(ctx context.Context) {
	reattacher, ok := l.deps.Runtimes["process"].(loopruntime.Reattacher)
	if !ok {
		return
	}
	for _, order := range canonicalOrdersBySequence(l.canonical) {
		if order.Status.IsTerminal() {
			// A done order's driver still open is reattached to be ended.
			l.reattachReviewDriver(ctx, reattacher, order)
			continue
		}
		l.reattachCook(ctx, reattacher, order)
		l.reattachReviewDriver(ctx, reattacher, order)
		for _, agent := range order.Agents {
			if agent.Status != state.AgentRunning && agent.Status != state.AgentBlocked || agent.SessionID == "" {
				continue
			}
			session, err := reattacher.Reattach(ctx, agent.SessionID)
			if err != nil {
				l.logger.Info("agent session not reattached", "order", order.OrderID, "agent", agent.ID, "session", agent.SessionID, "reason", err)
				continue
			}
			ref := state.AgentRef{OrderID: order.OrderID, AgentID: agent.ID}
			l.agents.handles[ref] = &agentHandle{session: session, worktree: agent.Worktree, writer: state.WritesCode(agent.Role)}
			l.logger.Info("agent session reattached", "order", order.OrderID, "agent", agent.ID, "session", session.ID())
			l.recordReattached(order.OrderID, agent.ID, session.ID())
		}
	}
}

// reattachCook makes the session of the order's running stage its active
// cook again, when that session still runs under its host or finished
// while the loop was down.
func (l *Loop) reattachCook(ctx context.Context, reattacher loopruntime.Reattacher, order state.OrderNode) {
	if _, active := l.cooks.activeCooksByOrder[order.OrderID]; active {
		return
	}
	for i, stage := range order.Stages {
		if stage.Status != state.StageDispatching && stage.Status != state.StageRunning || len(stage.Attempts) == 0 {
			continue
		}
		last := stage.Attempts[len(stage.Attempts)-1]
		attempt, ok := attemptNumber(last.AttemptID, order.OrderID, i)
		if last.SessionID == "" || !ok {
			continue
		}
		view, ok := legacyOrderView(l.canonical, order.OrderID)
		if !ok || i >= len(view.Stages) {
			return
		}
		session, err := reattacher.Reattach(ctx, last.SessionID)
		if err != nil {
			l.logger.Info("stage session not reattached", "order", order.OrderID, "stage", i, "session", last.SessionID, "reason", err)
			return
		}
		worktreeName, worktreePath := last.WorktreeName, l.projectDir
		if worktreeName != "" {
			worktreePath = l.worktreePath(worktreeName)
		}
		cook := &cookHandle{
			cookIdentity: cookIdentity{
				orderID:    order.OrderID,
				stageIndex: i,
				stage:      view.Stages[i],
				plan:       view.Plan,
			},
			orderStatus:       view.Status,
			session:           session,
			worktreeName:      worktreeName,
			worktreePath:      worktreePath,
			attempt:           attempt,
			generation:        l.nextDispatchGeneration(),
			displayName:       stringx.KitchenName(session.ID()),
			dispatchedRuntime: "process",
		}
		l.trackCookStarted(cook)
		if !last.StartedAt.IsZero() {
			cook.startedAt = last.StartedAt
		}
		l.cooks.activeCooksByOrder[order.OrderID] = cook
		if isScheduleStage(cook.stage) {
			l.baselineSchedulerWake(session.ID())
		}
		l.startSessionWatcher(ctx, cook, false)
		l.logger.Info("stage session reattached", "order", order.OrderID, "stage", i, "session", session.ID(), "attempt", attempt)
		l.recordReattached(order.OrderID, "stage "+strconv.Itoa(i), session.ID())
		return
	}
}

// attemptNumber reads the attempt number from a dispatch's attempt ID, as
// dispatchAttemptID builds it. ok is false for any other attempt, such as
// one adopted by an earlier startup.
func attemptNumber(attemptID, orderID string, stageIndex int) (int, bool) {
	prefix := strings.TrimSuffix(dispatchAttemptID(orderID, stageIndex, 0), "0")
	rest, found := strings.CutPrefix(attemptID, prefix)
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil && n >= 0
}

// detachSessions stops following the sessions that can run on without the
// loop, the stages' and the agents', and returns the rest, which must be
// stopped. Sessions already being stopped are among the rest.
func (l *Loop) detachSessions() []loopruntime.SessionHandle {
	var rest []loopruntime.SessionHandle
	running := make([]loopruntime.SessionHandle, 0, len(l.cooks.activeCooksByOrder)+len(l.agents.handles))
	for _, cook := range l.cooks.activeCooksByOrder {
		if cook != nil && cook.session != nil {
			running = append(running, cook.session)
		}
	}
	for _, parked := range l.cooks.reviewDrivers {
		running = append(running, parked.session)
	}
	for _, handle := range l.agents.handles {
		running = append(running, handle.session)
	}
	for _, session := range running {
		if !loopruntime.Detach(session) {
			rest = append(rest, session)
		}
	}
	for _, r := range l.agents.retiring {
		rest = append(rest, r.session)
	}
	return rest
}
