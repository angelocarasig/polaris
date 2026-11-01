package snapshot

import "time"

// appendOrderSessions adds the sessions canonical state knows from orders
// that the loop's cooks and recent history don't list: every agent's
// sessions, and every stage's past runs. Those lists are the loop's memory,
// empty for agents and cleared by a restart, so without this an agent's
// feed, or a stage's earlier run, has no session to show.
func appendOrderSessions(sessions []Session, orders []Order, costs map[string]float64, now time.Time) []Session {
	seen := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		seen[session.ID] = true
	}
	add := func(session Session) {
		if session.ID == "" || seen[session.ID] {
			return
		}
		seen[session.ID] = true
		session.TotalCostUSD = costs[session.ID]
		sessions = append(sessions, session)
	}
	for _, order := range orders {
		for _, agent := range order.Agents {
			// The latest session first, so it carries the agent's status.
			add(agentSession(agent, now))
			for _, attempt := range agent.Attempts {
				add(attemptSession(attempt, agent.ID, agent.Role, agent.Model))
			}
		}
		for _, stage := range order.Stages {
			add(Session{
				ID:           stage.SessionID,
				DisplayName:  stage.SessionID,
				Status:       stage.Status,
				Provider:     stage.Provider,
				Model:        stage.Model,
				LastActivity: lastTime(stage.CompletedAt, stage.StartedAt),
				TaskKey:      stage.TaskKey,
			})
			for _, attempt := range stage.EarlierAttempts {
				add(attemptSession(attempt, attempt.SessionID, stage.TaskKey, stage.Model))
			}
		}
	}
	return sessions
}

func agentSession(agent AgentView, now time.Time) Session {
	session := Session{
		ID:           agent.SessionID,
		DisplayName:  agent.ID,
		Status:       agent.Status,
		Model:        agent.Model,
		LastActivity: agent.LastActivity,
		TaskKey:      agent.Role,
	}
	if agent.Status == "running" && !agent.StartedAt.IsZero() {
		session.DurationSeconds = int64(now.Sub(agent.StartedAt).Seconds())
	}
	return session
}

func attemptSession(attempt StageAttempt, name, taskKey, model string) Session {
	return Session{
		ID:           attempt.SessionID,
		DisplayName:  name,
		Status:       attempt.Status,
		Model:        model,
		LastActivity: lastTime(attempt.CompletedAt, attempt.StartedAt),
		TaskKey:      taskKey,
	}
}

// lastTime returns end, or start when the run has not ended.
func lastTime(end, start time.Time) time.Time {
	if !end.IsZero() {
		return end
	}
	return start
}
