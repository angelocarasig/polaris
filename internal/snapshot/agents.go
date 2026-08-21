package snapshot

import "github.com/angelocarasig/polaris/internal/state"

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
			Attempts:     attempts,
		})
	}
	return out
}
