package agent

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// fakeClock advances only when slept, and records each sleep.
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func running(id string, last time.Time) Status {
	return Status{ID: id, Role: "student", Status: "running", LastActivity: last}
}

func TestWatchReportsAStatusChangeWithBackoff(t *testing.T) {
	clock := &fakeClock{now: t0}
	reads := 0
	read := func() ([]Status, error) {
		reads++
		a := running("a", clock.Now()) // busy, so never stalled
		if reads == 4 {
			a.Status = "done"
		}
		return []Status{a, {ID: "b", Status: "done"}}, nil
	}

	got, err := Watch(context.Background(), read, clock, 30*time.Second, 10*time.Minute)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
	want := Result{Changed: []Change{{ID: "a", From: "running", To: "done"}}, WaitedSeconds: 210}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

func TestWatchBackoffStopsAtTheMaximum(t *testing.T) {
	clock := &fakeClock{now: t0}
	reads := 0
	read := func() ([]Status, error) {
		reads++
		a := running("a", clock.Now())
		if reads == 8 {
			a.Status = "failed"
		}
		return []Status{a}, nil
	}
	if _, err := Watch(context.Background(), read, clock, 30*time.Second, 5*time.Minute); err != nil {
		t.Fatalf("Watch: %v", err)
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	if !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
}

// TestWatchReportsAStalledAgent returns when a running agent has gone
// longer than the current interval without activity.
func TestWatchReportsAStalledAgent(t *testing.T) {
	clock := &fakeClock{now: t0}
	read := func() ([]Status, error) {
		blocked := Status{ID: "w", Status: "blocked", LastActivity: t0}
		return []Status{running("a", t0), blocked}, nil
	}
	got, err := Watch(context.Background(), read, clock, 30*time.Second, 10*time.Minute)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// After 30s, idle 30s is not longer than 30s; after 90s, idle 90s is
	// longer than 60s. The blocked agent waits on the driver: not stalled.
	if want := []time.Duration{30 * time.Second, time.Minute}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
	if want := (Result{Stalled: []Stall{{ID: "a", IdleSeconds: 90}}, WaitedSeconds: 90}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

// TestWatchReportsAnAgentBlockedPastTheMaximum returns when a blocked agent
// has waited on the driver for longer than max, so a driver that missed its
// report still notices it.
func TestWatchReportsAnAgentBlockedPastTheMaximum(t *testing.T) {
	clock := &fakeClock{now: t0}
	read := func() ([]Status, error) {
		blocked := Status{ID: "w", Status: "blocked", LastActivity: t0.Add(-4 * time.Minute)}
		return []Status{running("a", clock.Now()), blocked}, nil
	}
	got, err := Watch(context.Background(), read, clock, 30*time.Second, 5*time.Minute)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// Blocked since t0-4m: 4m30s, then 5m30s at the second check.
	if want := []time.Duration{30 * time.Second, time.Minute}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
	if want := (Result{BlockedWaiting: []Stall{{ID: "w", IdleSeconds: 330}}, WaitedSeconds: 90}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

func TestWatchWithNoLiveAgentsReturnsAtOnce(t *testing.T) {
	clock := &fakeClock{now: t0}
	got, err := Watch(context.Background(), func() ([]Status, error) {
		return []Status{{ID: "a", Status: "done"}}, nil
	}, clock, 30*time.Second, 10*time.Minute)
	if err != nil || !got.NoLiveAgents || len(clock.sleeps) != 0 {
		t.Fatalf("result %+v, err %v, sleeps %v; want an immediate no-live-agents result", got, err, clock.sleeps)
	}
}

func TestWatchRejectsBadIntervals(t *testing.T) {
	for _, iv := range [][2]time.Duration{{0, time.Minute}, {time.Minute, 30 * time.Second}} {
		if _, err := Watch(context.Background(), func() ([]Status, error) { return nil, nil }, &fakeClock{}, iv[0], iv[1]); err == nil {
			t.Errorf("Watch(min %v, max %v) accepted", iv[0], iv[1])
		}
	}
}

// TestReadJoinsStateAndSessionMeta reads the order's agents from canonical
// state, with the latest activity and current action from each session's
// meta.json.
func TestReadJoinsStateAndSessionMeta(t *testing.T) {
	runtimeDir := t.TempDir()
	st := state.State{
		Orders: map[string]state.OrderNode{"42": {
			OrderID: "42",
			Status:  state.OrderActive,
			Agents: []state.AgentNode{
				{ID: "a", Role: "student", Skill: "learn", Model: "m", Status: state.AgentRunning, SessionID: "s-a",
					Branch: "b--a", Worktree: "42--a", Goal: "zoom", ReportPath: "r.md", LastActivity: t0},
				{ID: "q", Role: "tester", Skill: "test", Model: "m", Status: state.AgentQueued, LastActivity: t0},
			},
		}},
	}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), t0)); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(runtimeDir, "sessions", "s-a", "meta.json")
	if err := os.MkdirAll(filepath.Dir(meta), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(meta, []byte(`{"last_activity":"2026-12-01T09:05:00Z","current_action":"$ go test ./..."}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Read(runtimeDir, "42")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := []Status{
		{ID: "a", Role: "student", Skill: "learn", Model: "m", Status: "running", SessionID: "s-a", Branch: "b--a",
			Worktree: "42--a", Goal: "zoom", ReportPath: "r.md", LastActivity: t0.Add(5 * time.Minute), CurrentAction: "$ go test ./..."},
		{ID: "q", Role: "tester", Skill: "test", Model: "m", Status: "queued", LastActivity: t0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses = %+v\nwant %+v", got, want)
	}
	if _, err := Read(runtimeDir, "99"); err == nil {
		t.Fatal("Read of an unknown order succeeded")
	}
}
