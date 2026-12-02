package state

import (
	"fmt"
	"strings"
	"time"
)

// AgentStatus is the lifecycle status of an order's driver or agent.
type AgentStatus string

const (
	// AgentQueued is requested and waiting for its session.
	AgentQueued  AgentStatus = "queued"
	AgentRunning AgentStatus = "running"
	// AgentBlocked is running but reported it cannot go on without the
	// driver.
	AgentBlocked AgentStatus = "blocked"
	AgentDone    AgentStatus = "done"
	AgentFailed  AgentStatus = "failed"
	AgentStopped AgentStatus = "stopped"
)

// MaxLiveAgents is how many agents one order may have queued, running or
// blocked at once.
const MaxLiveAgents = 5

// IsLive reports whether an agent with this status holds one of its
// order's agent places: queued, running or blocked.
func (s AgentStatus) IsLive() bool {
	switch s {
	case AgentQueued, AgentRunning, AgentBlocked:
		return true
	}
	return false
}

// IsKnown reports whether s is one of the agent statuses.
func (s AgentStatus) IsKnown() bool {
	switch s {
	case AgentQueued, AgentRunning, AgentBlocked, AgentDone, AgentFailed, AgentStopped:
		return true
	}
	return false
}

// AgentRef names one agent of one order.
type AgentRef struct {
	OrderID string `json:"order_id"`
	AgentID string `json:"agent_id"`
}

// DriverNode is the session that owns an order.
type DriverNode struct {
	SessionID string      `json:"session_id"`
	Status    AgentStatus `json:"status"`
	// Open says the session is kept running, idle, after order ready: a
	// steer reaches it while the order is in review. It closes when the
	// order is done or the session ends.
	Open bool `json:"open"`
}

// AgentNode is one role agent an order runs, such as a teacher, student or
// reviewer. Its ID is unique within the order.
type AgentNode struct {
	ID     string      `json:"id"`
	Role   string      `json:"role"`
	Skill  string      `json:"skill"`
	Model  string      `json:"model"`
	Effort string      `json:"effort"`
	Status AgentStatus `json:"status"`
	// SessionID is the agent's current session; empty while queued.
	SessionID string `json:"session_id"`
	// Worktree is the worktree its session runs in; empty while queued.
	Worktree string `json:"worktree"`
	// Branch is the branch it works on: the order's, or a sub-branch of it.
	Branch string `json:"branch"`
	// BaseSHA is the commit a sub-branch started from; the agent's own
	// commits are those after it.
	BaseSHA    string `json:"base_sha"`
	BriefPath  string `json:"brief_path"`
	ReportPath string `json:"report_path"`
	// Goal is the condition the agent works toward, and Criteria how its
	// brief says to tell it is met.
	Goal     string   `json:"goal"`
	Criteria []string `json:"criteria"`
	// Resumes counts the sessions started because the one before exited
	// without a report, since the agent was requested or last reopened.
	Resumes int `json:"resumes"`
	// SpawnedBy is the agent that spawned this one, such as a student's
	// teacher; empty for the driver. Only it or the driver may reopen it.
	SpawnedBy string `json:"spawned_by"`
	// Discarded marks an agent the driver gave up on: a failed or stopped
	// agent, or a finished one discarded with --reject. On a sub-branch its
	// worktree and branch were removed and order ready does not count its
	// commits; on the order branch nothing was removed. It cannot be
	// reopened.
	Discarded bool `json:"discarded"`
	// ReopenPrompt is the message a finished agent was reopened with, such
	// as a teacher's corrections; its next session resumes its conversation
	// with it. Empty once that session starts.
	ReopenPrompt string `json:"reopen_prompt"`
	// AllowMarkdown lets the agent create new markdown files, which the
	// enforcement hooks refuse otherwise.
	AllowMarkdown bool      `json:"allow_markdown"`
	RequestedAt   time.Time `json:"requested_at"`
	StartedAt     time.Time `json:"started_at"`
	LastActivity  time.Time `json:"last_activity"`
	// BlockedAt is when the agent reported it cannot go on without the
	// driver; zero once a steer unblocks it. An agent that ends blocked
	// keeps it.
	BlockedAt time.Time `json:"blocked_at"`
	// Attempts are the agent's sessions, oldest first.
	Attempts []AttemptNode `json:"attempts"`
}

// NextAttemptKind is why an agent's session after prev started: "resume"
// when prev ended without a report, "reopen" when prev finished and the
// agent was reopened, "retry" when prev failed or was stopped.
func NextAttemptKind(prev AttemptNode) string {
	switch {
	case strings.Contains(prev.Error, "without a report"):
		return "resume"
	case prev.Status == AttemptCompleted:
		return "reopen"
	default:
		return "retry"
	}
}

// Visits are when each of the agent's visits began, oldest first: its
// first session, each session it was reopened for, and its request while
// it waits for its first session or a reopened one. A resumed or retried
// session continues the visit before it. Never nil.
func (a AgentNode) Visits() []time.Time {
	visits := []time.Time{}
	for i, attempt := range a.Attempts {
		if i == 0 || NextAttemptKind(a.Attempts[i-1]) == "reopen" {
			visits = append(visits, attempt.StartedAt)
		}
	}
	if a.Status == AgentQueued && (len(a.Attempts) == 0 || a.ReopenPrompt != "") {
		visits = append(visits, a.RequestedAt)
	}
	return visits
}

// CloneDriver returns a copy of driver that shares nothing with it.
func CloneDriver(driver *DriverNode) *DriverNode {
	if driver == nil {
		return nil
	}
	out := *driver
	return &out
}

// CloneAgents returns a copy of agents that shares nothing with it.
func CloneAgents(agents []AgentNode) []AgentNode {
	if agents == nil {
		return nil
	}
	out := make([]AgentNode, len(agents))
	for i, agent := range agents {
		agent.Attempts = cloneAttempts(agent.Attempts)
		if agent.Criteria != nil {
			agent.Criteria = append([]string(nil), agent.Criteria...)
		}
		out[i] = agent
	}
	return out
}

// validateAgents checks an order's driver and agents: a known driver
// status; unique agent IDs and known statuses; no more than MaxLiveAgents
// live, and none once the order ended; a running or blocked agent with a
// running attempt and a finished one with none; attempt IDs unique across
// the state.
func validateAgents(orderID string, order OrderNode, seenAttemptIDs map[string]string) error {
	if order.Driver != nil && !order.Driver.Status.IsKnown() {
		return fmt.Errorf("order %q driver has unknown status %q", orderID, order.Driver.Status)
	}
	live := 0
	for _, agent := range order.Agents {
		if !agent.Status.IsLive() {
			continue
		}
		live++
		if order.Status.IsTerminal() {
			return fmt.Errorf("order %q is %s but agent %q is %s", orderID, order.Status, agent.ID, agent.Status)
		}
	}
	if live > MaxLiveAgents {
		return fmt.Errorf("order %q has %d live agents, more than %d", orderID, live, MaxLiveAgents)
	}

	agents := order.Agents
	seen := make(map[string]bool, len(agents))
	for _, agent := range agents {
		if agent.ID == "" {
			return fmt.Errorf("order %q has an agent with no id", orderID)
		}
		if seen[agent.ID] {
			return fmt.Errorf("order %q has agent %q twice", orderID, agent.ID)
		}
		seen[agent.ID] = true

		running := 0
		for _, a := range agent.Attempts {
			if a.Status == AttemptLaunching || a.Status == AttemptRunning {
				running++
			}
			if a.AttemptID == "" {
				continue
			}
			loc := fmt.Sprintf("order %q agent %q", orderID, agent.ID)
			if prevLoc, exists := seenAttemptIDs[a.AttemptID]; exists {
				return fmt.Errorf("attempt %q appears in both %s and %s", a.AttemptID, prevLoc, loc)
			}
			seenAttemptIDs[a.AttemptID] = loc
		}
		switch agent.Status {
		case AgentQueued:
			if running > 0 {
				return fmt.Errorf("order %q agent %q is queued but has a running attempt", orderID, agent.ID)
			}
		case AgentRunning, AgentBlocked:
			if running != 1 {
				return fmt.Errorf("order %q agent %q is %s with %d running attempts", orderID, agent.ID, agent.Status, running)
			}
		case AgentDone, AgentFailed, AgentStopped:
			if running > 0 {
				return fmt.Errorf("order %q agent %q is %s but has a running attempt", orderID, agent.ID, agent.Status)
			}
		default:
			return fmt.Errorf("order %q agent %q has unknown status %q", orderID, agent.ID, agent.Status)
		}
	}
	return nil
}

// validateAgentSessions checks that agent_sessions and the agents agree: each
// entry names an agent with an attempt in that session, and each agent
// attempt's session is listed.
func (s *State) validateAgentSessions() error {
	for sessionID, ref := range s.AgentSessions {
		order := s.Orders[ref.OrderID]
		agent, found := order.agent(ref.AgentID)
		if !found {
			return fmt.Errorf("agent session %q names agent %q of order %q, which has no such agent", sessionID, ref.AgentID, ref.OrderID)
		}
		ran := false
		for _, a := range agent.Attempts {
			if a.SessionID == sessionID {
				ran = true
			}
		}
		if !ran {
			return fmt.Errorf("agent session %q names agent %q of order %q, which has no attempt with that session", sessionID, ref.AgentID, ref.OrderID)
		}
	}
	for orderID, order := range s.Orders {
		for _, agent := range order.Agents {
			for _, a := range agent.Attempts {
				if a.SessionID == "" {
					continue
				}
				if ref, ok := s.AgentSessions[a.SessionID]; !ok || ref != (AgentRef{OrderID: orderID, AgentID: agent.ID}) {
					return fmt.Errorf("agent %q of order %q ran session %q, which agent_sessions does not list", agent.ID, orderID, a.SessionID)
				}
			}
		}
	}
	return nil
}

// agent returns the order's agent with id.
func (o OrderNode) agent(id string) (AgentNode, bool) {
	for _, a := range o.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return AgentNode{}, false
}

// readOnlyRoles are the roles whose agents never change the branch they
// work on, so any number of them may share the order branch.
var readOnlyRoles = map[string]bool{"gatherer": true, "reviewer": true, "auditor": true, "teacher": true, "profiler": true}

// WritesCode reports whether an agent of role may change its branch. A role
// Polaris does not know counts as a writer.
func WritesCode(role string) bool {
	return !readOnlyRoles[strings.TrimSpace(role)]
}

// DriverReady reports whether the order's current driver, the session of
// its latest drive stage, has run `polaris order ready`. A later round's
// drive stage runs another session, which is not ready until it says so.
func (o OrderNode) DriverReady() bool {
	if o.Driver == nil || o.Driver.Status != AgentDone {
		return false
	}
	for i := len(o.Stages) - 1; i >= 0; i-- {
		if o.Stages[i].Kind != StageKindDrive {
			continue
		}
		attempts := o.Stages[i].Attempts
		return len(attempts) > 0 && attempts[len(attempts)-1].SessionID == o.Driver.SessionID
	}
	return false
}

// OrderBranchWriter returns the order's live writer on the order branch.
// There is at most one, so two agents never edit the order worktree at
// once, and while there is one nothing else commits there.
func (o OrderNode) OrderBranchWriter() (AgentNode, bool) {
	orderBranch := ""
	if o.Delivery != nil {
		orderBranch = o.Delivery.Branch
	}
	for _, agent := range o.Agents {
		if agent.Status.IsLive() && agent.Branch == orderBranch && WritesCode(agent.Role) {
			return agent, true
		}
	}
	return AgentNode{}, false
}
