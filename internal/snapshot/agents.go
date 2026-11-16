package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
)

// maxHandoverFiles caps the handover documents listed for one order, so a
// long-running order cannot grow every snapshot without bound.
const maxHandoverFiles = 50

// handoverFiles lists an order's handover documents that exist: the
// driver's plan.md, then the brief.md and report.md of each of the order's
// agents, in request order. The driver's log.md is not one: the issue page
// shows the driver's feed, where each decision is made. Only those paths are stat'ed. Past maxHandoverFiles, the
// oldest agents' files are left out. Never nil.
func handoverFiles(runtimeDir, orderID string, agents []state.AgentNode) []HandoverFile {
	stat := func(kind, agentID, path string) (HandoverFile, bool) {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return HandoverFile{}, false
		}
		rel, err := filepath.Rel(runtimeDir, path)
		if err != nil {
			return HandoverFile{}, false
		}
		return HandoverFile{Kind: kind, AgentID: agentID, Path: filepath.ToSlash(rel), Bytes: info.Size(), UpdatedAt: info.ModTime().UTC()}, true
	}
	var driverFiles, agentFiles []HandoverFile
	add := func(list *[]HandoverFile, kind, agentID, path string) {
		if len(driverFiles)+len(agentFiles) >= maxHandoverFiles {
			return
		}
		if f, ok := stat(kind, agentID, path); ok {
			*list = append(*list, f)
		}
	}
	add(&driverFiles, "plan", "", agent.PlanPath(runtimeDir, orderID))
	// Newest agent first, report before brief, so the cap drops the oldest;
	// then reversed into request order.
	for i := len(agents) - 1; i >= 0; i-- {
		add(&agentFiles, "report", agents[i].ID, agent.ReportPath(runtimeDir, orderID, agents[i].ID))
		add(&agentFiles, "brief", agents[i].ID, agent.BriefPath(runtimeDir, orderID, agents[i].ID))
	}
	slices.Reverse(agentFiles)
	return append(append([]HandoverFile{}, driverFiles...), agentFiles...)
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
	return &DriverView{SessionID: driver.SessionID, Status: string(driver.Status), Open: driver.Open}
}

// orderDone reports whether an order with status is done: completed or
// cancelled, as its tracker issue's done or cancelled state, or a close,
// makes it.
func orderDone(status string) bool {
	switch state.OrderLifecycleStatus(status) {
	case state.OrderCompleted, state.OrderCancelled:
		return true
	}
	return false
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
			Criteria:     append([]string{}, a.Criteria...),
			Resumes:      a.Resumes,
			SpawnedBy:    a.SpawnedBy,
			RequestedAt:  a.RequestedAt,
			StartedAt:    a.StartedAt,
			LastActivity: a.LastActivity,
			BlockedAt:    a.BlockedAt,
			Attempts:     attempts,
		})
	}
	return out
}
