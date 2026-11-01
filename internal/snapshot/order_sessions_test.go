package snapshot

import (
	"testing"
	"time"
)

func TestAppendOrderSessionsListsAgentsAndPastRuns(t *testing.T) {
	now := time.Date(2026, 12, 1, 11, 20, 0, 0, time.UTC)
	started := now.Add(-5 * time.Minute)
	cook := Session{ID: "drive-2", Status: "running"}
	orders := []Order{{
		ID: "ALE-1",
		Stages: []Stage{{
			TaskKey:   "drive",
			SessionID: "drive-2",
			Status:    "running",
			EarlierAttempts: []StageAttempt{
				{SessionID: "drive-1", Status: "cancelled", StartedAt: started},
			},
		}},
		Agents: []AgentView{{
			ID: "gatherer-1", Role: "gatherer", Model: "opus", Status: "failed",
			SessionID: "g1-a1",
			Attempts: []StageAttempt{
				{SessionID: "g1-a0", Status: "completed"},
				{SessionID: "g1-a1", Status: "completed"},
			},
		}, {
			ID: "gatherer-3", Role: "gatherer", Status: "running", SessionID: "g3-a0", StartedAt: started,
		}},
	}}

	got := appendOrderSessions([]Session{cook}, orders, map[string]float64{"g3-a0": 0.5}, now)

	byID := make(map[string]Session, len(got))
	for _, session := range got {
		if _, dup := byID[session.ID]; dup {
			t.Fatalf("session %q listed twice", session.ID)
		}
		byID[session.ID] = session
	}
	for _, id := range []string{"drive-2", "drive-1", "g1-a0", "g1-a1", "g3-a0"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("session %q missing", id)
		}
	}
	if got := byID["g1-a1"]; got.Status != "failed" || got.DisplayName != "gatherer-1" {
		t.Errorf("latest agent session = %+v, want the agent's status and name", got)
	}
	if got := byID["g3-a0"]; got.DurationSeconds != 300 || got.TotalCostUSD != 0.5 {
		t.Errorf("running agent session = %+v, want 300s and its cost", got)
	}
	if got := byID["drive-2"]; got != cook {
		t.Errorf("cook session = %+v, want it left as the loop listed it", got)
	}
}
