package reducer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// Agent branch modes: work on the order branch itself, or on a sub-branch
// of it in a worktree of the agent's own.
const (
	AgentBranchOrder = "order"
	AgentBranchSub   = "sub"
)

// agentIDPattern keeps agent IDs fit for branch and worktree names.
var agentIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// AgentRequestedPayload is the payload of an agent_requested event. Branch
// is AgentBranchOrder (the default) or AgentBranchSub.
type AgentRequestedPayload struct {
	OrderID   string `json:"order_id"`
	AgentID   string `json:"agent_id"`
	Role      string `json:"role"`
	Skill     string `json:"skill"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Branch    string `json:"branch"`
	BriefPath string `json:"brief_path"`
	Goal      string `json:"goal"`
	// Criteria are how the agent's brief says to tell its goal is met.
	Criteria []string `json:"criteria"`
	// AllowMarkdown lets the agent create new markdown files.
	AllowMarkdown bool `json:"allow_markdown"`
	// SpawnedBy is the agent that asked for this one; empty for the driver.
	SpawnedBy string `json:"spawned_by"`
}

// AgentEventPayload is the payload of the other agent events. Each reads
// only its own fields: agent_started SessionID and Worktree, agent_reported
// ReportPath and Blocked, agent_failed Error, agent_stopped Reason.
// agent_finished and agent_failed name the session that ended in
// SessionID, and are ignored when it is not the agent's current session.
type AgentEventPayload struct {
	OrderID   string `json:"order_id"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Worktree  string `json:"worktree"`
	// BaseSHA is, on agent_started, the commit a new sub-branch started
	// from.
	BaseSHA    string `json:"base_sha"`
	ReportPath string `json:"report_path"`
	// Blocked marks a report the agent cannot go on from without the
	// driver.
	Blocked bool   `json:"blocked"`
	Error   string `json:"error"`
	Reason  string `json:"reason"`
	// Caller is the agent that sent an agent_reopened; empty for the
	// driver.
	Caller string `json:"caller"`
}

// AgentEffectPayload is the payload of agent_worktree and agent_spawn: the
// agent to prepare or start. The loop reads the rest from canonical state.
type AgentEffectPayload struct {
	OrderID string `json:"order_id"`
	AgentID string `json:"agent_id"`
}

// reduceAgentRequested queues an agent and plans its worktree, for a
// sub-branch, then its session. A request for an agent that failed or was
// stopped queues it again under the same ID, keeping its earlier sessions;
// a request for any other agent the order already has changes nothing. A
// request past state.MaxLiveAgents is refused.
func reduceAgentRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload AgentRequestedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce agent_requested: %w", err)
	}
	order, err := openAgentOrder(current, payload.OrderID)
	if err != nil {
		return current, nil, err
	}
	id := strings.TrimSpace(payload.AgentID)
	existing, found := agentIndex(order, id)
	if found {
		switch order.Agents[existing].Status {
		case state.AgentFailed, state.AgentStopped:
		default:
			return current, nil, nil
		}
	}
	if order.DriverReady() {
		return current, nil, fmt.Errorf("order %q is ready: its driver ran polaris order ready, so it takes no new agent %s", order.OrderID, id)
	}
	agent, err := newAgent(order, payload, event)
	if err != nil {
		return current, nil, err
	}
	if live := liveAgents(order); len(live) >= state.MaxLiveAgents {
		return current, nil, fmt.Errorf("order %q has %d live agents, the most it may run: %s; wait for one to finish or stop one",
			order.OrderID, len(live), strings.Join(live, ", "))
	}
	if onOrderBranch := order.Delivery != nil && agent.Branch == order.Delivery.Branch; onOrderBranch && state.WritesCode(agent.Role) {
		if writer, busy := order.OrderBranchWriter(); busy {
			return current, nil, fmt.Errorf("order %q already has a writer on its branch, %s (%s, %s); spawn %s with --branch sub",
				order.OrderID, writer.ID, writer.Role, writer.Status, agent.ID)
		}
		if rewrite := branchRewrite(order); rewrite != "" {
			return current, nil, fmt.Errorf("order %q cannot take a writer on its branch while %s; spawn %s with --branch sub, or wait until it ends",
				order.OrderID, rewrite, agent.ID)
		}
	}

	kinds := []EffectType{EffectAgentSpawn}
	if strings.TrimSpace(payload.Branch) == AgentBranchSub {
		kinds = []EffectType{EffectAgentWorktree, EffectAgentSpawn}
	}
	effects := make([]Effect, 0, len(kinds))
	for i, kind := range kinds {
		effect, err := makeEffect(event, i, kind, AgentEffectPayload{OrderID: order.OrderID, AgentID: agent.ID})
		if err != nil {
			return current, nil, fmt.Errorf("reduce agent_requested: %w", err)
		}
		effects = append(effects, effect)
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	if found {
		// A retry keeps its sessions, and the start of the sub-branch it
		// works on again.
		agent.Attempts = order.Agents[existing].Attempts
		if agent.Branch == order.Agents[existing].Branch {
			agent.BaseSHA = order.Agents[existing].BaseSHA
		}
		order.Agents[existing] = agent
	} else {
		order.Agents = append(order.Agents, agent)
	}
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, effects, nil
}

// reduceAgentReopened queues a finished agent again with the message in
// Reason, such as a teacher's corrections to its student. Its report no
// longer counts, so it must report again; its branch, base and earlier
// runs are kept, and the loop resumes its conversation with the message.
// A failed or stopped agent that ran without reporting is reopened the
// same way, resuming its last session; one that never ran, or reported,
// is spawned again instead. A live agent is steered instead. It counts against the order's cap, and a writer on the order
// branch obeys the one-writer rule as a new one would.
func reduceAgentReopened(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload AgentEventPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce agent_reopened: %w", err)
	}
	order, err := openAgentOrder(current, payload.OrderID)
	if err != nil {
		return current, nil, err
	}
	id := strings.TrimSpace(payload.AgentID)
	i, found := agentIndex(order, id)
	if !found {
		return current, nil, fmt.Errorf("agent %q not found in order %q", id, order.OrderID)
	}
	agent := order.Agents[i]
	message := strings.TrimSpace(payload.Reason)
	ended := agent.Status == state.AgentFailed || agent.Status == state.AgentStopped
	switch {
	case ended && (agent.ReportPath != "" || len(agent.Attempts) == 0):
		return current, nil, fmt.Errorf("agent %s is %s; spawn it again instead of reopening it", id, agent.Status)
	case !ended && agent.Status != state.AgentDone:
		return current, nil, fmt.Errorf("agent %s is %s, not finished; steer it instead", id, agent.Status)
	case agent.Discarded:
		return current, nil, fmt.Errorf("agent %s's work was discarded, with its branch and worktree, so it cannot be reopened; spawn a new agent", id)
	case message == "":
		return current, nil, fmt.Errorf("reopening agent %s needs a message saying what to do", id)
	case order.DriverReady():
		return current, nil, fmt.Errorf("order %q is ready: its driver ran polaris order ready, so agent %s cannot be reopened", order.OrderID, id)
	}
	if caller := strings.TrimSpace(payload.Caller); caller != "" && caller != agent.SpawnedBy {
		if agent.SpawnedBy == "" {
			return current, nil, fmt.Errorf("agent %s was spawned by the driver; only the driver may reopen it, not %s", id, caller)
		}
		return current, nil, fmt.Errorf("agent %s was spawned by %s; only %s or the driver may reopen it, not %s", id, agent.SpawnedBy, agent.SpawnedBy, caller)
	}
	if live := liveAgents(order); len(live) >= state.MaxLiveAgents {
		return current, nil, fmt.Errorf("order %q has %d live agents, the most it may run: %s; wait for one to finish or stop one",
			order.OrderID, len(live), strings.Join(live, ", "))
	}
	if onOrderBranch := order.Delivery != nil && agent.Branch == order.Delivery.Branch; onOrderBranch && state.WritesCode(agent.Role) {
		if writer, busy := order.OrderBranchWriter(); busy {
			return current, nil, fmt.Errorf("order %q already has a writer on its branch, %s (%s, %s); wait for it before reopening %s",
				order.OrderID, writer.ID, writer.Role, writer.Status, id)
		}
		if rewrite := branchRewrite(order); rewrite != "" {
			return current, nil, fmt.Errorf("order %q cannot take a writer on its branch while %s; wait until it ends before reopening %s",
				order.OrderID, rewrite, id)
		}
	}
	effect, err := makeEffect(event, 0, EffectAgentSpawn, AgentEffectPayload{OrderID: order.OrderID, AgentID: id})
	if err != nil {
		return current, nil, fmt.Errorf("reduce agent_reopened: %w", err)
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	agent = order.Agents[i]
	agent.Status = state.AgentQueued
	agent.ReopenPrompt = message
	// Each correction round gets the full budget of resumes.
	agent.Resumes = 0
	agent.ReportPath = ""
	agent.BlockedAt = time.Time{}
	agent.RequestedAt = event.Timestamp
	agent.LastActivity = event.Timestamp
	order.Agents[i] = agent
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, []Effect{effect}, nil
}

// newAgent builds a queued agent from a request, or says what the request
// is missing.
func newAgent(order state.OrderNode, p AgentRequestedPayload, event ingest.StateEvent) (state.AgentNode, error) {
	id := strings.TrimSpace(p.AgentID)
	switch {
	case id == "":
		return state.AgentNode{}, fmt.Errorf("agent id is empty")
	case !agentIDPattern.MatchString(id):
		return state.AgentNode{}, fmt.Errorf("agent id %q has characters other than a-z, 0-9 and -", id)
	}
	agent := state.AgentNode{
		ID:            id,
		Role:          strings.TrimSpace(p.Role),
		Skill:         strings.TrimSpace(p.Skill),
		Model:         strings.TrimSpace(p.Model),
		Effort:        strings.TrimSpace(p.Effort),
		Status:        state.AgentQueued,
		BriefPath:     strings.TrimSpace(p.BriefPath),
		Goal:          strings.TrimSpace(p.Goal),
		Criteria:      trimmedNonEmpty(p.Criteria),
		AllowMarkdown: p.AllowMarkdown,
		RequestedAt:   event.Timestamp,
		LastActivity:  event.Timestamp,
	}
	for field, value := range map[string]string{"role": agent.Role, "skill": agent.Skill, "model": agent.Model} {
		if value == "" {
			return state.AgentNode{}, fmt.Errorf("agent %q has no %s", id, field)
		}
	}
	if by := strings.TrimSpace(p.SpawnedBy); by != "" {
		if _, ok := agentIndex(order, by); !ok {
			return state.AgentNode{}, fmt.Errorf("agent %q is spawned by %q, which order %q does not have", id, by, order.OrderID)
		}
		agent.SpawnedBy = by
	}

	orderBranch := ""
	if order.Delivery != nil {
		orderBranch = order.Delivery.Branch
	}
	switch mode := strings.TrimSpace(p.Branch); mode {
	case "", AgentBranchOrder:
		agent.Branch = orderBranch
	case AgentBranchSub:
		if orderBranch == "" {
			return state.AgentNode{}, fmt.Errorf("order %q has no branch to start agent %q's sub-branch from", order.OrderID, id)
		}
		agent.Branch = orderBranch + "--" + id
	default:
		return state.AgentNode{}, fmt.Errorf("agent %q branch %q is neither %s nor %s", id, mode, AgentBranchOrder, AgentBranchSub)
	}
	return agent, nil
}

// trimmedNonEmpty is values trimmed, without the empty ones; nil when none
// is left.
func trimmedNonEmpty(values []string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// agentTransition is how one agent event moves an agent: from the statuses
// it applies to, what it does. Other statuses ignore the event.
type agentTransition struct {
	from  []state.AgentStatus
	apply func(orderID string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent)
}

var agentTransitions = map[ingest.EventType]agentTransition{
	ingest.EventAgentStarted: {
		from: []state.AgentStatus{state.AgentQueued},
		apply: func(orderID string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent) {
			a.Status = state.AgentRunning
			a.SessionID = strings.TrimSpace(p.SessionID)
			a.Worktree = strings.TrimSpace(p.Worktree)
			a.ReopenPrompt = ""
			if base := strings.TrimSpace(p.BaseSHA); base != "" {
				a.BaseSHA = base
			}
			a.StartedAt = event.Timestamp
			a.Attempts = append(a.Attempts, state.AttemptNode{
				AttemptID:    agentAttemptID(orderID, a),
				SessionID:    a.SessionID,
				Status:       state.AttemptRunning,
				StartedAt:    event.Timestamp,
				WorktreeName: a.Worktree,
			})
		},
	},
	ingest.EventAgentReported: {
		from: []state.AgentStatus{state.AgentRunning, state.AgentBlocked},
		apply: func(_ string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent) {
			a.ReportPath = strings.TrimSpace(p.ReportPath)
			if p.Blocked && a.Status != state.AgentBlocked {
				a.Status = state.AgentBlocked
				a.BlockedAt = event.Timestamp
			}
		},
	},
	ingest.EventAgentSteered: {
		from: []state.AgentStatus{state.AgentRunning, state.AgentBlocked},
		apply: func(_ string, a *state.AgentNode, _ AgentEventPayload, _ ingest.StateEvent) {
			a.Status = state.AgentRunning
			a.BlockedAt = time.Time{}
		},
	},
	ingest.EventAgentResumed: {
		from: []state.AgentStatus{state.AgentRunning, state.AgentBlocked},
		apply: func(orderID string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent) {
			endAgentAttempt(orderID, a, state.AttemptNode{Status: state.AttemptFailed, Error: strings.TrimSpace(p.Reason)}, event)
			a.Status = state.AgentRunning
			a.Resumes++
			a.SessionID = strings.TrimSpace(p.SessionID)
			a.Attempts = append(a.Attempts, state.AttemptNode{
				AttemptID:    agentAttemptID(orderID, a),
				SessionID:    a.SessionID,
				Status:       state.AttemptRunning,
				StartedAt:    event.Timestamp,
				WorktreeName: a.Worktree,
			})
		},
	},
	ingest.EventAgentFinished: {
		from: []state.AgentStatus{state.AgentRunning, state.AgentBlocked},
		apply: func(orderID string, a *state.AgentNode, _ AgentEventPayload, event ingest.StateEvent) {
			end := state.AttemptNode{Status: state.AttemptCompleted}
			if a.Status == state.AgentBlocked {
				end.Reason = "finished while blocked on the driver"
			}
			a.Status = state.AgentDone
			endAgentAttempt(orderID, a, end, event)
		},
	},
	ingest.EventAgentFailed: {
		from: []state.AgentStatus{state.AgentQueued, state.AgentRunning, state.AgentBlocked},
		apply: func(orderID string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent) {
			a.Status = state.AgentFailed
			endAgentAttempt(orderID, a, state.AttemptNode{Status: state.AttemptFailed, Error: strings.TrimSpace(p.Error)}, event)
		},
	},
	ingest.EventAgentStopped: {
		from: []state.AgentStatus{state.AgentQueued, state.AgentRunning, state.AgentBlocked},
		apply: func(orderID string, a *state.AgentNode, p AgentEventPayload, event ingest.StateEvent) {
			a.Status = state.AgentStopped
			endAgentAttempt(orderID, a, state.AttemptNode{Status: state.AttemptCancelled, Reason: strings.TrimSpace(p.Reason)}, event)
		},
	},
	ingest.EventAgentDiscarded: {
		from: []state.AgentStatus{state.AgentFailed, state.AgentStopped, state.AgentDone},
		apply: func(_ string, a *state.AgentNode, _ AgentEventPayload, _ ingest.StateEvent) {
			a.Discarded = true
		},
	},
}

// endsSession reports whether event records an agent's session ending.
// Such an event names the session; one without a session is an agent that
// never started, such as a spawn failure.
func endsSession(event ingest.StateEvent) bool {
	switch ingest.EventType(event.Type) {
	case ingest.EventAgentFinished, ingest.EventAgentFailed:
		return true
	}
	return false
}

// agentAttemptID names the agent's next attempt; attempt IDs are unique
// across the state.
func agentAttemptID(orderID string, a *state.AgentNode) string {
	return fmt.Sprintf("%s-agent-%s-%d", orderID, a.ID, len(a.Attempts))
}

// reduceAgentEvent applies one of the agent events after agent_requested.
// An agent that is not in a status the event applies to is left as it is,
// so a repeated or late event is harmless; an agent the order does not
// have is an error.
func reduceAgentEvent(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	transition := agentTransitions[ingest.EventType(event.Type)]
	var payload AgentEventPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce %s: %w", event.Type, err)
	}
	// A session can report after its order ended or left the state; the
	// order's agents were stopped with it, so the event changes nothing.
	order, ok := current.Orders[strings.TrimSpace(payload.OrderID)]
	if !ok || order.Status.IsTerminal() {
		return current, nil, nil
	}
	id := strings.TrimSpace(payload.AgentID)
	i, found := agentIndex(order, id)
	if !found {
		return current, nil, fmt.Errorf("agent %q not found in order %q", id, order.OrderID)
	}
	if !agentStatusIn(order.Agents[i].Status, transition.from) {
		return current, nil, nil
	}
	if endsSession(event) && strings.TrimSpace(payload.SessionID) != "" && strings.TrimSpace(payload.SessionID) != order.Agents[i].SessionID {
		// An earlier session of an agent that was requested again: its end
		// says nothing about the retry.
		return current, nil, nil
	}

	next := current.Clone()
	order = next.Orders[order.OrderID]
	agent := order.Agents[i]
	transition.apply(order.OrderID, &agent, payload, event)
	agent.LastActivity = event.Timestamp
	order.Agents[i] = agent
	order.UpdatedAt = event.Timestamp
	if agent.SessionID != "" {
		if next.AgentSessions == nil {
			next.AgentSessions = map[string]state.AgentRef{}
		}
		next.AgentSessions[agent.SessionID] = state.AgentRef{OrderID: order.OrderID, AgentID: agent.ID}
	}
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)

	// main moved while the order-branch writer worked; now that it has
	// ended, the rebase it was waiting for can start.
	writer, wasWriting := current.Orders[order.OrderID].OrderBranchWriter()
	if !wasWriting || writer.ID != agent.ID || agent.Status.IsLive() || !owesRebase(order) {
		return next, nil, nil
	}
	effects := newEffectBatch(event)
	if err := effects.rebaseOrder(order, next.MainHeadSHA); err != nil {
		return current, nil, fmt.Errorf("reduce %s rebase: %w", event.Type, err)
	}
	return next, effects.effects, nil
}

// stopAgentsOfEndedOrders stops every live agent of an order that has
// ended, whatever ended it: a cancel, a failure, a merge or a closed PR. It
// runs after every event, so no path that ends an order can leave its
// agents running.
func stopAgentsOfEndedOrders(next state.State, event ingest.StateEvent) state.State {
	var ended []string
	for orderID, order := range next.Orders {
		if order.Status.IsTerminal() && len(liveAgents(order)) > 0 {
			ended = append(ended, orderID)
		}
	}
	if len(ended) == 0 {
		return next
	}
	// The handler may have returned its input unchanged: copy before
	// writing, so the caller's state is never touched.
	next = next.Clone()
	for _, orderID := range ended {
		order := next.Orders[orderID]
		for i := range order.Agents {
			agent := &order.Agents[i]
			if !agent.Status.IsLive() {
				continue
			}
			agent.Status = state.AgentStopped
			agent.LastActivity = event.Timestamp
			endAgentAttempt(orderID, agent, state.AttemptNode{Status: state.AttemptCancelled, Reason: "order " + string(order.Status)}, event)
		}
		next.Orders[orderID] = order
	}
	return next
}

// DriverReadyPayload is the payload of driver_ready.
type DriverReadyPayload struct {
	OrderID   string `json:"order_id"`
	SessionID string `json:"session_id"`
}

// reduceDriverReady records that the driver session named finished its
// order. The loop completes the drive stage when that session ends; a later
// drive stage runs another session, which must say so again.
func reduceDriverReady(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var p DriverReadyPayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce driver_ready: %w", err)
	}
	order, err := openAgentOrder(current, p.OrderID)
	if err != nil {
		return current, nil, err
	}
	sessionID := strings.TrimSpace(p.SessionID)
	if sessionID == "" {
		return current, nil, fmt.Errorf("driver_ready for order %q names no session", order.OrderID)
	}
	next := current.Clone()
	order = next.Orders[order.OrderID]
	order.Driver = &state.DriverNode{SessionID: sessionID, Status: state.AgentDone}
	order.UpdatedAt = event.Timestamp
	next.Orders[order.OrderID] = order
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// dropOrder takes an order out of next, with its agents' sessions in
// agent_sessions. Its simulator leases are reclaimed after the event.
func dropOrder(next *state.State, orderID string) {
	delete(next.Orders, orderID)
	for sessionID, ref := range next.AgentSessions {
		if ref.OrderID == orderID {
			delete(next.AgentSessions, sessionID)
		}
	}
}

// endAgentAttempt ends the agent's running attempt with end's status, error
// and reason. An agent that never started, and so has none, gets an attempt
// recording why it ended when there is a why, so a spawn failure is kept.
func endAgentAttempt(orderID string, a *state.AgentNode, end state.AttemptNode, event ingest.StateEvent) {
	for j := range a.Attempts {
		attempt := &a.Attempts[j]
		if attempt.Status == state.AttemptLaunching || attempt.Status == state.AttemptRunning {
			attempt.Status = end.Status
			attempt.CompletedAt = event.Timestamp
			attempt.Error = end.Error
			attempt.Reason = end.Reason
			return
		}
	}
	if end.Error == "" && end.Reason == "" {
		return
	}
	end.AttemptID = agentAttemptID(orderID, a)
	end.CompletedAt = event.Timestamp
	a.Attempts = append(a.Attempts, end)
}

// openAgentOrder returns the order an agent event names, which must still
// be open.
func openAgentOrder(current state.State, orderID string) (state.OrderNode, error) {
	orderID = strings.TrimSpace(orderID)
	order, ok := current.Orders[orderID]
	if !ok {
		return state.OrderNode{}, fmt.Errorf("order %q not found", orderID)
	}
	if order.Status.IsTerminal() {
		return state.OrderNode{}, fmt.Errorf("order %q is %s", orderID, order.Status)
	}
	return order, nil
}

func agentIndex(order state.OrderNode, id string) (int, bool) {
	for i, agent := range order.Agents {
		if agent.ID == id {
			return i, true
		}
	}
	return -1, false
}

// branchRewrite says what is rebasing the order branch: a busy land or
// resolve stage, or a rebase onto main in flight (owed with no stage
// running, so planned). Empty when nothing is.
func branchRewrite(order state.OrderNode) string {
	for _, stage := range order.Stages {
		switch stage.Status {
		case state.StageDispatching, state.StageRunning, state.StageReview:
			if stage.Kind.RewritesBranch() {
				return fmt.Sprintf("its %s stage is %s", stage.Kind, stage.Status)
			}
		}
	}
	if order.Delivery != nil && order.Delivery.SyncPending && !hasBusyStage(order) {
		return "a rebase onto main is in flight"
	}
	return ""
}

// liveAgents names the order's live agents as "id (role, status)".
func liveAgents(order state.OrderNode) []string {
	var live []string
	for _, agent := range order.Agents {
		if agent.Status.IsLive() {
			live = append(live, fmt.Sprintf("%s (%s, %s)", agent.ID, agent.Role, agent.Status))
		}
	}
	return live
}

func agentStatusIn(status state.AgentStatus, statuses []state.AgentStatus) bool {
	for _, s := range statuses {
		if s == status {
			return true
		}
	}
	return false
}
