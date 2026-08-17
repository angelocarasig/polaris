package state

import (
	"fmt"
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

// IsLive reports whether an agent with this status holds one of its
// order's agent places: queued, running or blocked.
func (s AgentStatus) IsLive() bool {
	switch s {
	case AgentQueued, AgentRunning, AgentBlocked:
		return true
	}
	return false
}

// DriverNode is the session that owns an order.
type DriverNode struct {
	SessionID string      `json:"session_id"`
	Status    AgentStatus `json:"status"`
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
	Branch     string `json:"branch"`
	BriefPath  string `json:"brief_path"`
	ReportPath string `json:"report_path"`
	// Goal is the condition the agent works toward.
	Goal         string    `json:"goal"`
	RequestedAt  time.Time `json:"requested_at"`
	StartedAt    time.Time `json:"started_at"`
	LastActivity time.Time `json:"last_activity"`
	// Attempts are the agent's sessions, oldest first.
	Attempts []AttemptNode `json:"attempts"`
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
		out[i] = agent
	}
	return out
}

// validateAgents checks an order's agents: unique IDs and known statuses,
// a running or blocked agent with a running attempt and a finished one
// with none, and attempt IDs unique across the state.
func validateAgents(orderID string, agents []AgentNode, seenAttemptIDs map[string]string) error {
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
