package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
)

// handoverFiles lists an order's handover documents that exist: plan.md,
// log.md, then each agent's brief.md and report.md, by agent ID. Never nil.
func handoverFiles(runtimeDir, orderID string) []HandoverFile {
	files := []HandoverFile{}
	add := func(kind, agentID, path string) {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		rel, err := filepath.Rel(runtimeDir, path)
		if err != nil {
			return
		}
		files = append(files, HandoverFile{Kind: kind, AgentID: agentID, Path: filepath.ToSlash(rel), Bytes: info.Size(), UpdatedAt: info.ModTime().UTC()})
	}
	add("plan", "", agent.PlanPath(runtimeDir, orderID))
	add("log", "", agent.LogPath(runtimeDir, orderID))
	entries, _ := os.ReadDir(filepath.Join(agent.OrderDir(runtimeDir, orderID), "agents"))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		add("brief", id, agent.BriefPath(runtimeDir, orderID, id))
		add("report", id, agent.ReportPath(runtimeDir, orderID, id))
	}
	return files
}

// simulatorsView converts the simulator pool; its leases are never nil.
func simulatorsView(pool state.SimulatorPool) SimulatorsView {
	leases := make([]SimLeaseView, 0, len(pool.Leases))
	for _, lease := range pool.Leases {
		view := SimLeaseView{
			LeaseID:     lease.LeaseID,
			OrderID:     lease.OrderID,
			Holder:      lease.Holder(),
			Name:        lease.Name,
			Status:      string(lease.Status),
			UDID:        lease.UDID,
			Error:       lease.Error,
			RequestedAt: lease.RequestedAt,
			GrantedAt:   lease.GrantedAt,
			Behind:      pool.Behind(lease.LeaseID),
		}
		who := lease.OrderID + "/" + view.Holder
		switch lease.Status {
		case state.SimHeld:
			view.Summary = fmt.Sprintf("%s holds %s", who, lease.Name)
		case state.SimCloning:
			view.Summary = fmt.Sprintf("%s is getting %s", who, lease.Name)
		case state.SimFailed:
			view.Summary = fmt.Sprintf("%s failed to get a simulator: %s", who, lease.Error)
		default:
			view.Summary = fmt.Sprintf("%s waiting, behind %s", who, view.Behind)
		}
		leases = append(leases, view)
	}
	return SimulatorsView{Capacity: pool.Capacity, Leases: leases}
}

func driverView(driver *state.DriverNode) *DriverView {
	if driver == nil {
		return nil
	}
	return &DriverView{SessionID: driver.SessionID, Status: string(driver.Status)}
}

// agentViews converts an order's agents; never nil, so an order without
// agents shows an empty list.
func agentViews(agents []state.AgentNode) []AgentView {
	out := make([]AgentView, 0, len(agents))
	for _, a := range agents {
		var attempts []StageAttempt
		for _, attempt := range a.Attempts {
			attempts = append(attempts, StageAttempt{
				AttemptID:   attempt.AttemptID,
				SessionID:   attempt.SessionID,
				Status:      string(attempt.Status),
				StartedAt:   attempt.StartedAt,
				CompletedAt: attempt.CompletedAt,
				Error:       attempt.Error,
				Reason:      attempt.Reason,
			})
		}
		out = append(out, AgentView{
			ID:           a.ID,
			Role:         a.Role,
			Skill:        a.Skill,
			Model:        a.Model,
			Effort:       a.Effort,
			Status:       string(a.Status),
			SessionID:    a.SessionID,
			Worktree:     a.Worktree,
			Branch:       a.Branch,
			BriefPath:    a.BriefPath,
			ReportPath:   a.ReportPath,
			Goal:         a.Goal,
			RequestedAt:  a.RequestedAt,
			StartedAt:    a.StartedAt,
			LastActivity: a.LastActivity,
			BlockedAt:    a.BlockedAt,
			Attempts:     attempts,
		})
	}
	return out
}
