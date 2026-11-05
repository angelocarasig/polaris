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
	// wakeAfter, when set, ends a wakeable sleep early.
	wakeAfter time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

// Sleep advances the clock by d, or by wakeAfter when it is shorter and
// ctx can be woken, as a wake signal arriving partway through.
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if c.wakeAfter > 0 && c.wakeAfter < d && ctx.Done() != nil {
		d = c.wakeAfter
	}
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func running(id string, last time.Time) Status {
	return Status{ID: id, Role: "student", Status: "running", LastActivity: last}
}

// watchCalls runs Watch n times, each call carrying on from the token the
// one before printed, as a driver calling it in a loop does, and returns
// the last result.
func watchCalls(t *testing.T, n int, read func() ([]Status, error), clock *fakeClock, first, longest time.Duration, since *Token) Result {
	t.Helper()
	var got Result
	for i := 0; i < n; i++ {
		var err error
		got, err = Watch(context.Background(), read, clock, nil, first, longest, since)
		if err != nil {
			t.Fatalf("Watch %d: %v", i+1, err)
		}
		if since, err = DecodeToken(got.Token); err != nil {
			t.Fatalf("Watch %d token: %v", i+1, err)
		}
	}
	return got
}

// TestWatchWaitsOnceThenReturns makes one bounded wait per call: when
// nothing happened in it, the call says so and hands back a token, so the
// driver calls it again instead of one call outliving its shell.
func TestWatchWaitsOnceThenReturns(t *testing.T) {
	clock := &fakeClock{now: t0}
	read := func() ([]Status, error) { return []Status{running("a", clock.Now())}, nil }
	got, err := Watch(context.Background(), read, clock, nil, 30*time.Second, 9*time.Minute, nil)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if want := []time.Duration{30 * time.Second}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want one wait of %v", clock.sleeps, want)
	}
	token, err := DecodeToken(got.Token)
	if err != nil || !got.NothingChanged || got.WaitedSeconds != 30 || token.IntervalMillis != 30000 {
		t.Fatalf("result = %+v (token %+v, %v); want nothing changed after 30s and the interval kept", got, token, err)
	}
}

// TestWatchBacksOffAcrossCalls doubles the wait from call to call, through
// the token, up to max, and reports a change made between calls at once.
func TestWatchBacksOffAcrossCalls(t *testing.T) {
	clock := &fakeClock{now: t0}
	done := false
	read := func() ([]Status, error) {
		a := running("a", clock.Now()) // busy, so never stalled
		if done {
			a.Status = "done"
		}
		return []Status{a}, nil
	}
	last := watchCalls(t, 7, read, clock, 30*time.Second, 9*time.Minute, nil)
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 9 * time.Minute, 9 * time.Minute}
	if !reflect.DeepEqual(clock.sleeps, want) || !last.NothingChanged {
		t.Fatalf("sleeps = %v, want %v, each call returning nothing changed", clock.sleeps, want)
	}

	done = true
	since, _ := DecodeToken(last.Token)
	clock.sleeps = nil
	got, err := Watch(context.Background(), read, clock, nil, 30*time.Second, 9*time.Minute, since)
	if err != nil || len(clock.sleeps) != 0 || got.NothingChanged || !reflect.DeepEqual(got.Changed, []Change{{ID: "a", From: "running", To: "done"}}) {
		t.Fatalf("result = %+v, %v after sleeps %v; want a's change at once", got, err, clock.sleeps)
	}
}

// TestWatchReportsAChangeAfterItsWait reports a status that moved during
// the call's wait.
func TestWatchReportsAChangeAfterItsWait(t *testing.T) {
	clock := &fakeClock{now: t0}
	reads := 0
	read := func() ([]Status, error) {
		reads++
		a := running("a", clock.Now())
		if reads == 2 {
			a.Status = "done"
		}
		return []Status{a, {ID: "b", Status: "done"}}, nil
	}
	got, err := Watch(context.Background(), read, clock, nil, 30*time.Second, 9*time.Minute, nil)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	got.Token = ""
	if want := (Result{Changed: []Change{{ID: "a", From: "running", To: "done"}}, WaitedSeconds: 30}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

// TestWatchReportsAStalledAgent reports a running agent that has gone
// longer than the call's wait without activity.
func TestWatchReportsAStalledAgent(t *testing.T) {
	clock := &fakeClock{now: t0}
	read := func() ([]Status, error) {
		blocked := Status{ID: "w", Status: "blocked", LastActivity: t0}
		return []Status{running("a", t0), blocked}, nil
	}
	// After 30s, idle 30s is not longer than 30s; the next call waits 60s,
	// and idle 90s is. The blocked agent waits on the driver: not stalled.
	got := watchCalls(t, 2, read, clock, 30*time.Second, 9*time.Minute, nil)
	if want := []time.Duration{30 * time.Second, time.Minute}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
	got.Token = ""
	if want := (Result{Stalled: []Stall{{ID: "a", IdleSeconds: 90}}, WaitedSeconds: 60}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

// TestWatchReportsAnAgentBlockedPastTheMaximum reports a blocked agent
// that has waited on the driver for longer than max, so a driver that
// missed its report still notices it.
func TestWatchReportsAnAgentBlockedPastTheMaximum(t *testing.T) {
	clock := &fakeClock{now: t0}
	read := func() ([]Status, error) {
		blocked := Status{ID: "w", Status: "blocked", LastActivity: t0.Add(-4 * time.Minute)}
		return []Status{running("a", clock.Now()), blocked}, nil
	}
	// Blocked since t0-4m: 4m30s after the first call, 5m30s after the second.
	got := watchCalls(t, 2, read, clock, 30*time.Second, 5*time.Minute, nil)
	got.Token = ""
	if want := (Result{BlockedWaiting: []Stall{{ID: "w", IdleSeconds: 330}}, WaitedSeconds: 60}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

// TestWatchSinceReportsAChangeMadeBetweenCalls compares with the statuses
// the last watch saw, so a change made while the driver was busy is
// reported at once instead of being taken as the new baseline.
func TestWatchSinceReportsAChangeMadeBetweenCalls(t *testing.T) {
	clock := &fakeClock{now: t0}
	since := &Token{Statuses: map[string]string{"a": "running", "b": "running"}, IntervalMillis: 60000}
	read := func() ([]Status, error) {
		return []Status{{ID: "a", Status: "done", LastActivity: t0}, running("b", t0)}, nil
	}
	got, err := Watch(context.Background(), read, clock, nil, 30*time.Second, 9*time.Minute, since)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if len(clock.sleeps) != 0 || !reflect.DeepEqual(got.Changed, []Change{{ID: "a", From: "running", To: "done"}}) {
		t.Fatalf("result = %+v after sleeps %v, want a's change at once", got, clock.sleeps)
	}
	if got.Token == "" {
		t.Fatal("result has no token for the next watch")
	}
}

// TestWatchSinceKeepsBackingOff waits twice the interval the last watch
// reached, up to max, instead of starting from min.
func TestWatchSinceKeepsBackingOff(t *testing.T) {
	for _, tc := range []struct {
		lastMillis int64
		want       time.Duration
	}{{120000, 4 * time.Minute}, {480000, 9 * time.Minute}} {
		clock := &fakeClock{now: t0}
		since := &Token{Statuses: map[string]string{"a": "running"}, IntervalMillis: tc.lastMillis}
		read := func() ([]Status, error) { return []Status{running("a", clock.Now())}, nil }
		got, err := Watch(context.Background(), read, clock, nil, 30*time.Second, 9*time.Minute, since)
		if err != nil {
			t.Fatalf("Watch: %v", err)
		}
		next, err := DecodeToken(got.Token)
		if !reflect.DeepEqual(clock.sleeps, []time.Duration{tc.want}) || err != nil || next.IntervalMillis != tc.want.Milliseconds() {
			t.Fatalf("after %dms: sleeps %v, token %+v (%v); want one wait of %v, kept in the token", tc.lastMillis, clock.sleeps, next, err, tc.want)
		}
	}
}

// TestWatchSinceDoesNotReReportAStall leaves out a stall the last watch
// reported while the agent has done nothing since, until max has passed.
func TestWatchSinceDoesNotReReportAStall(t *testing.T) {
	idleSince := t0.Add(-time.Hour)
	stalled := func() ([]Status, error) { return []Status{running("a", idleSince)}, nil }
	clock := &fakeClock{now: t0}
	first, err := Watch(context.Background(), stalled, clock, nil, 30*time.Second, 9*time.Minute, nil)
	if err != nil || len(first.Stalled) != 1 {
		t.Fatalf("first watch = %+v, %v; want a's stall", first, err)
	}
	since, err := DecodeToken(first.Token)
	if err != nil {
		t.Fatal(err)
	}

	// Reported at t0+30s. The calls waiting 1m, 2m and 4m end within max
	// (9m) of that report and stay quiet; the one waiting 8m, ending at
	// t0+15m30s, reports it again.
	clock.sleeps = nil
	quiet := watchCalls(t, 3, stalled, clock, 30*time.Second, 9*time.Minute, since)
	if !quiet.NothingChanged {
		t.Fatalf("third watch = %+v, want nothing new while a's stall stands reported", quiet)
	}
	since, _ = DecodeToken(quiet.Token)
	again := watchCalls(t, 1, stalled, clock, 30*time.Second, 9*time.Minute, since)
	if want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Fatalf("sleeps = %v, want %v", clock.sleeps, want)
	}
	if len(again.Stalled) != 1 {
		t.Fatalf("last watch = %+v, want a's stall again once max passed", again)
	}
}

func TestDecodeTokenRefusesGarbage(t *testing.T) {
	if _, err := DecodeToken("not a token"); err == nil {
		t.Fatal("garbage decoded")
	}
}

// TestWatchWakesOnAChange returns as soon as an agent moves, not when the
// backed-off wait is up: a gatherer that reports ten seconds into the
// driver's eight-minute wait is heard after ten seconds.
func TestWatchWakesOnAChange(t *testing.T) {
	clock := &fakeClock{now: t0, wakeAfter: 10 * time.Second}
	reads := 0
	read := func() ([]Status, error) {
		reads++
		a := running("gatherer-2", clock.Now())
		if reads > 1 {
			a.Status = "done"
		}
		return []Status{a}, nil
	}
	since := &Token{Statuses: map[string]string{"gatherer-2": "running"}, IntervalMillis: (4 * time.Minute).Milliseconds()}
	got, err := Watch(context.Background(), read, clock, make(chan struct{}), 30*time.Second, 9*time.Minute, since)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if !reflect.DeepEqual(got.Changed, []Change{{ID: "gatherer-2", From: "running", To: "done"}}) || got.WaitedSeconds != 10 {
		t.Fatalf("result = %+v, want gatherer-2's change after 10s", got)
	}
	token, err := DecodeToken(got.Token)
	if err != nil || token.IntervalMillis != (8*time.Minute).Milliseconds() {
		t.Fatalf("token = %+v (%v), want the 8m wait kept for the next call", token, err)
	}
}

// TestWatchWakeWithoutChangeKeepsWaiting waits out the wait when a wake
// shows no agent moved, then checks for stalls as before.
func TestWatchWakeWithoutChangeKeepsWaiting(t *testing.T) {
	clock := &fakeClock{now: t0, wakeAfter: 10 * time.Second}
	read := func() ([]Status, error) { return []Status{running("a", clock.Now())}, nil }
	since := &Token{Statuses: map[string]string{"a": "running"}, IntervalMillis: (15 * time.Second).Milliseconds()}
	got, err := Watch(context.Background(), read, clock, make(chan struct{}), 30*time.Second, 9*time.Minute, since)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if want := []time.Duration{10 * time.Second, 10 * time.Second, 10 * time.Second}; !reflect.DeepEqual(clock.sleeps, want) || !got.NothingChanged || got.WaitedSeconds != 30 {
		t.Fatalf("result = %+v after sleeps %v, want nothing changed after %v", got, clock.sleeps, want)
	}
}

// TestWatchRechecksWithoutWakes reads the agents every WakeRecheck when no
// wake comes, in case one was missed.
func TestWatchRechecksWithoutWakes(t *testing.T) {
	clock := &fakeClock{now: t0}
	reads := 0
	read := func() ([]Status, error) {
		reads++
		a := running("a", clock.Now())
		if reads > 2 {
			a.Status = "done"
		}
		return []Status{a}, nil
	}
	got, err := Watch(context.Background(), read, clock, make(chan struct{}), 2*time.Minute, 9*time.Minute, nil)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if want := []time.Duration{WakeRecheck, WakeRecheck}; !reflect.DeepEqual(clock.sleeps, want) || len(got.Changed) != 1 {
		t.Fatalf("result = %+v after sleeps %v, want a's change after %v", got, clock.sleeps, want)
	}
}

func TestWatchWithNoLiveAgentsReturnsAtOnce(t *testing.T) {
	clock := &fakeClock{now: t0}
	got, err := Watch(context.Background(), func() ([]Status, error) {
		return []Status{{ID: "a", Status: "done"}}, nil
	}, clock, nil, 30*time.Second, 9*time.Minute, nil)
	if err != nil || !got.NoLiveAgents || len(clock.sleeps) != 0 {
		t.Fatalf("result %+v, err %v, sleeps %v; want an immediate no-live-agents result", got, err, clock.sleeps)
	}
}

func TestWatchRejectsBadIntervals(t *testing.T) {
	// Over 9 minutes, one call would outlive the shell that runs it.
	for _, iv := range [][2]time.Duration{{0, time.Minute}, {time.Minute, 30 * time.Second}, {time.Minute, 10 * time.Minute}} {
		if _, err := Watch(context.Background(), func() ([]Status, error) { return nil, nil }, &fakeClock{}, nil, iv[0], iv[1], nil); err == nil {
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
