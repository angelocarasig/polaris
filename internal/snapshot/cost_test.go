package snapshot

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/mise"
)

// writeSessionCost writes a session's meta.json with its cost, as a
// finished session leaves it.
func writeSessionCost(t *testing.T, runtimeDir, sessionID string, cost float64) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"session_id": sessionID, "status": "exited", "total_cost_usd": cost})
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, filepath.Join(runtimeDir, "sessions", sessionID, "meta.json"), string(data))
}

// TestLoadSnapshotCostsEverySession is the live gate's order 7: its driver
// and agents finished, the scheduler still running. The total sums every
// session the snapshot knows: live cooks at their live cost, finished
// sessions, the driver, every attempt of every agent and earlier stage
// attempts, at the cost their meta.json records. Each session's own cost
// is in session_costs, and a finished session in the list shows its cost.
// A session the snapshot does not know, from an earlier run, is not
// counted.
func TestLoadSnapshotCostsEverySession(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 9, 55, 0, 0, time.UTC)
	costs := map[string]float64{
		"schedule-1":   0.30, // meta lags the live cost below
		"7-driver":     1.17,
		"7-earlier":    0.05,
		"pilot-1-a0":   1.02,
		"student-2-a0": 0.01,
		"student-2-a1": 0.02,
		"old-run":      9.99,
	}
	for id, cost := range costs {
		writeSessionCost(t, dir, id, cost)
	}
	loopState := loop.LoopState{
		Status: "running",
		ActiveCooks: []loop.CookSummary{
			{SessionID: "schedule-1", OrderID: "schedule", TaskKey: "schedule", Status: "running", TotalCostUSD: 0.44},
		},
		RecentHistory: []mise.HistoryItem{
			{SessionID: "7-driver", OrderID: "7", TaskKey: "drive", Status: "completed", CompletedAt: now.Add(-time.Minute)},
		},
		Projection: projection.SnapshotView{Orders: []projection.OrderProjection{{
			ID: "7", Status: string(state.OrderInReview),
			Stages: []projection.StageProjection{{
				TaskKey: "drive", Status: "completed", SessionID: "7-driver",
				EarlierAttempts: []projection.AttemptProjection{{SessionID: "7-earlier"}},
			}},
			Driver: &state.DriverNode{SessionID: "7-driver", Status: state.AgentDone},
			Agents: []state.AgentNode{
				{ID: "pilot-1", Status: state.AgentDone, SessionID: "pilot-1-a0", Attempts: []state.AttemptNode{{SessionID: "pilot-1-a0"}}},
				{ID: "student-2", Status: state.AgentDone, SessionID: "student-2-a1", Attempts: []state.AttemptNode{{SessionID: "student-2-a0"}, {SessionID: "student-2-a1"}}},
			},
		}}},
	}

	snap, err := LoadSnapshot(dir, now, loopState)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{
		"schedule-1": 0.44, "7-driver": 1.17, "7-earlier": 0.05,
		"pilot-1-a0": 1.02, "student-2-a0": 0.01, "student-2-a1": 0.02,
	}
	total := 0.0
	for id, cost := range want {
		total += cost
		if got := snap.SessionCosts[id]; math.Abs(got-cost) > 1e-9 {
			t.Errorf("session_costs[%s] = %v, want %v", id, got, cost)
		}
	}
	if _, ok := snap.SessionCosts["old-run"]; ok || len(snap.SessionCosts) != len(want) {
		t.Errorf("session_costs = %v, want only the sessions the snapshot knows", snap.SessionCosts)
	}
	if math.Abs(snap.TotalCostUSD-total) > 1e-9 {
		t.Errorf("total_cost_usd = %v, want %v, every known session", snap.TotalCostUSD, total)
	}
	for _, s := range snap.Sessions {
		if s.ID == "7-driver" && math.Abs(s.TotalCostUSD-1.17) > 1e-9 {
			t.Errorf("the finished driver session costs %v in the list, want 1.17 from its meta", s.TotalCostUSD)
		}
	}

	// A session whose meta changes is read again.
	writeSessionCost(t, dir, "student-2-a1", 0.05)
	future := now.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "sessions", "student-2-a1", "meta.json"), future, future); err != nil {
		t.Fatal(err)
	}
	snap, err = LoadSnapshot(dir, now, loopState)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.SessionCosts["student-2-a1"]; math.Abs(got-0.05) > 1e-9 {
		t.Errorf("after its meta changed, session_costs[student-2-a1] = %v, want 0.05", got)
	}
}
