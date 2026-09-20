// Package agent reads an order's role agents for the driver: what each is
// doing, and when one changes or stalls. It only reads state; the driver
// acts through control commands the loop applies.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// Status is one agent as the driver sees it.
type Status struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Skill      string `json:"skill"`
	Model      string `json:"model"`
	Status     string `json:"status"`
	SessionID  string `json:"session_id"`
	Branch     string `json:"branch"`
	Worktree   string `json:"worktree"`
	Goal       string `json:"goal"`
	ReportPath string `json:"report_path"`
	// LastActivity is the later of the agent's last event and its session's
	// last output.
	LastActivity time.Time `json:"last_activity"`
	// CurrentAction is what the agent's session is doing, from its meta.
	CurrentAction string `json:"current_action"`
}

// Read returns the agents of an order, in request order, from canonical
// state in runtimeDir and each session's meta.json; only those named in
// only, when any are, such as a teacher watching its student.
func Read(runtimeDir, orderID string, only ...string) ([]Status, error) {
	snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
	if err != nil {
		return nil, err
	}
	order, ok := snapshot.State.Orders[orderID]
	if !ok {
		return nil, fmt.Errorf("order %q not found", orderID)
	}
	statuses := make([]Status, 0, len(order.Agents))
	for _, a := range order.Agents {
		if len(only) > 0 && !slices.Contains(only, a.ID) {
			continue
		}
		s := Status{
			ID: a.ID, Role: a.Role, Skill: a.Skill, Model: a.Model, Status: string(a.Status),
			SessionID: a.SessionID, Branch: a.Branch, Worktree: a.Worktree, Goal: a.Goal,
			ReportPath: a.ReportPath,
		}
		meta, err := agentSessionMeta(runtimeDir, a)
		if err != nil {
			return nil, err
		}
		s.LastActivity, s.CurrentAction = meta.LastActivity, meta.CurrentAction
		statuses = append(statuses, s)
	}
	return statuses, nil
}

// LastActivity is the later of the agent's last event and its session's
// last output.
func LastActivity(runtimeDir string, a state.AgentNode) (time.Time, error) {
	meta, err := agentSessionMeta(runtimeDir, a)
	return meta.LastActivity, err
}

// agentSessionMeta reads the agent's session meta, with LastActivity raised
// to the agent's last event when that is later.
func agentSessionMeta(runtimeDir string, a state.AgentNode) (sessionMeta, error) {
	var meta sessionMeta
	if a.SessionID != "" {
		var err error
		if meta, err = readSessionMeta(runtimeDir, a.SessionID); err != nil {
			return sessionMeta{}, err
		}
	}
	if a.LastActivity.After(meta.LastActivity) {
		meta.LastActivity = a.LastActivity
	}
	return meta, nil
}

type sessionMeta struct {
	LastActivity  time.Time `json:"last_activity"`
	CurrentAction string    `json:"current_action"`
}

// readSessionMeta reads a session's meta.json; a session the monitor has not
// written one for yet has none.
func readSessionMeta(runtimeDir, sessionID string) (sessionMeta, error) {
	data, err := os.ReadFile(filepath.Join(runtimeDir, "sessions", sessionID, "meta.json"))
	if errors.Is(err, os.ErrNotExist) {
		return sessionMeta{}, nil
	}
	if err != nil {
		return sessionMeta{}, fmt.Errorf("read session %s meta: %w", sessionID, err)
	}
	var meta sessionMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return sessionMeta{}, fmt.Errorf("session %s meta is not valid JSON: %w", sessionID, err)
	}
	return meta, nil
}

func isLive(status string) bool {
	return state.AgentStatus(status).IsLive()
}
