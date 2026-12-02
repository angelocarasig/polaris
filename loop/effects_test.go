package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

type fakeEffectClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeEffectClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeEffectClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newEffectTestLoop(t *testing.T) (*Loop, *fakeEffectClock) {
	t.Helper()
	logger, _ := newTestLogger()
	tc := newTestLoop(t, logger)
	clock := &fakeEffectClock{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	tc.loop.deps.Now = clock.Now
	// Load canonical state up front, as the running loop does, so the first
	// event doesn't bootstrap a fresh ledger over the one the test seeds.
	if err := tc.loop.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	return tc.loop, clock
}

func noopTestEffect(id, orderID string) reducer.Effect {
	payload := []byte(`{}`)
	if orderID != "" {
		payload = []byte(fmt.Sprintf(`{"order_id":%q}`, orderID))
	}
	return reducer.Effect{EffectID: id, Type: reducer.EffectNoopTest, Payload: payload}
}

// pumpEffects runs rounds of drainEffects, waiting for started handlers to
// finish between rounds so their results are applied on the next round.
func pumpEffects(t *testing.T, l *Loop, rounds int) {
	t.Helper()
	for range rounds {
		if err := l.drainEffects(context.Background()); err != nil {
			t.Fatalf("drain effects: %v", err)
		}
		l.effectExecutor().wg.Wait()
	}
	if err := l.applyEffectResults(); err != nil {
		t.Fatalf("apply effect results: %v", err)
	}
}

func ledgerRecord(t *testing.T, l *Loop, id string) reducer.EffectLedgerRecord {
	t.Helper()
	record, ok := l.effectLedger.Get(id)
	if !ok {
		t.Fatalf("ledger record %s missing", id)
	}
	return record
}

func countingHandler(calls *atomic.Int32) EffectHandler {
	return func(context.Context, reducer.Effect) EffectResult {
		calls.Add(1)
		return EffectResult{Status: reducer.EffectResultCompleted}
	}
}

func TestEffectExecutorRunsRegisteredEffectOnce(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	var calls atomic.Int32
	if err := l.registerEffectHandler(reducer.EffectNoopTest, countingHandler(&calls)); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", "o1"))

	pumpEffects(t, l, 5)

	if got := calls.Load(); got != 1 {
		t.Fatalf("handler ran %d times, want 1", got)
	}
	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerDone || record.Result == nil || record.Result.Status != reducer.EffectResultCompleted {
		t.Fatalf("record = %+v, want done/completed", record)
	}

	snapshot, err := reducer.ReadSnapshot(filepath.Join(l.runtimeDir, "state.snapshot.json"))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if len(snapshot.EffectLedger) != 1 || snapshot.EffectLedger[0].Status != reducer.EffectLedgerDone {
		t.Fatalf("persisted ledger = %+v, want one done record", snapshot.EffectLedger)
	}
}

func TestEffectExecutorNeverRunsLegacyKinds(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	legacy := []reducer.EffectType{
		reducer.EffectDispatch, reducer.EffectCleanup, reducer.EffectWriteProjection, reducer.EffectAck,
	}
	var calls atomic.Int32
	for i, kind := range legacy {
		if err := l.registerEffectHandler(kind, countingHandler(&calls)); err == nil {
			t.Fatalf("registering legacy kind %q should fail", kind)
		}
		// Bypass registration to prove the ledger, not only the registry,
		// keeps legacy kinds from running.
		l.effectExecutor().handlers[kind] = countingHandler(&calls)
		l.effectLedger.Record(reducer.Effect{EffectID: "legacy-" + strconv.Itoa(i), Type: kind, Payload: []byte(`{"order_id":"o1"}`)})
	}

	pumpEffects(t, l, 3)

	if got := calls.Load(); got != 0 {
		t.Fatalf("legacy handlers ran %d times, want 0", got)
	}
	for i := range legacy {
		record := ledgerRecord(t, l, "legacy-"+strconv.Itoa(i))
		if record.Status != reducer.EffectLedgerDone || record.Result == nil || record.Result.Status != reducer.EffectResultDeferred {
			t.Fatalf("legacy record = %+v, want done/deferred", record)
		}
	}
}

func TestEffectExecutorRerunsEffectLeftRunningByCrash(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	snapshot := reducer.DurableSnapshot{
		State: state.State{Orders: map[string]state.OrderNode{}, LastEventID: "4"},
		EffectLedger: []reducer.EffectLedgerRecord{{
			EffectID: "e1",
			Effect:   noopTestEffect("e1", "o1"),
			Status:   reducer.EffectLedgerRunning,
			Attempts: 1,
		}},
	}
	if err := reducer.WriteSnapshotAtomic(l.canonicalSnapshotPath(), snapshot); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	if loaded, err := l.loadCanonicalSnapshot(); err != nil || !loaded {
		t.Fatalf("load snapshot = (%v, %v)", loaded, err)
	}
	if got := ledgerRecord(t, l, "e1").Status; got != reducer.EffectLedgerPending {
		t.Fatalf("restored status = %s, want pending", got)
	}

	var calls atomic.Int32
	if err := l.registerEffectHandler(reducer.EffectNoopTest, countingHandler(&calls)); err != nil {
		t.Fatalf("register: %v", err)
	}
	pumpEffects(t, l, 5)

	if got := calls.Load(); got != 1 {
		t.Fatalf("handler ran %d times after restore, want 1", got)
	}
	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerDone || record.Attempts != 2 {
		t.Fatalf("record = %+v, want done after attempt 2", record)
	}
}

func TestEffectExecutorCompactsLedger(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	var calls atomic.Int32
	if err := l.registerEffectHandler(reducer.EffectNoopTest, countingHandler(&calls)); err != nil {
		t.Fatalf("register: %v", err)
	}
	for i := range 1000 {
		l.effectLedger.Record(noopTestEffect("e"+strconv.Itoa(i), ""))
	}

	for round := 0; len(l.effectLedger.Pending()) > 0 || len(l.effectLedger.InFlight()) > 0; round++ {
		if round > 1000 {
			t.Fatal("effects did not settle")
		}
		pumpEffects(t, l, 1)
		if done := countLedgerStatus(l, reducer.EffectLedgerDone); done > effectLedgerKeep+effectMaxConcurrent {
			t.Fatalf("round %d: ledger holds %d done records", round, done)
		}
	}
	pumpEffects(t, l, 1)

	if got := calls.Load(); got != 1000 {
		t.Fatalf("handler ran %d times, want 1000", got)
	}
	if done := countLedgerStatus(l, reducer.EffectLedgerDone); done > effectLedgerKeep {
		t.Fatalf("ledger holds %d done records, want <= %d", done, effectLedgerKeep)
	}
}

func countLedgerStatus(l *Loop, status reducer.EffectLedgerStatus) int {
	n := 0
	for _, record := range l.effectLedger.All() {
		if record.Status == status {
			n++
		}
	}
	return n
}

func TestEffectExecutorSerializesEffectsPerOrder(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	var (
		mu       sync.Mutex
		started  []string
		inFlight = map[string]int{}
		overlap  bool
	)
	handler := func(_ context.Context, effect reducer.Effect) EffectResult {
		key := effectLaneKey(effect)
		mu.Lock()
		started = append(started, effect.EffectID)
		inFlight[key]++
		if inFlight[key] > 1 {
			overlap = true
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		inFlight[key]--
		mu.Unlock()
		return EffectResult{Status: reducer.EffectResultCompleted}
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("a1", "o1"))
	l.effectLedger.Record(noopTestEffect("b1", "o2"))
	l.effectLedger.Record(noopTestEffect("a2", "o1"))
	l.effectLedger.Record(noopTestEffect("a3", "o1"))

	if err := l.drainEffects(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := len(l.effectExecutor().running); got != 2 {
		t.Fatalf("first round started %d effects, want 2 (one per order)", got)
	}
	l.effectExecutor().wg.Wait()
	pumpEffects(t, l, 5)

	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Fatal("two effects for the same order ran at the same time")
	}
	var order1 []string
	for _, id := range started {
		if id != "b1" {
			order1 = append(order1, id)
		}
	}
	if !slices.Equal(order1, []string{"a1", "a2", "a3"}) {
		t.Fatalf("order o1 effects ran as %v, want ledger order", order1)
	}
}

func TestEffectExecutorCapsConcurrency(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	release := make(chan struct{})
	handler := func(ctx context.Context, _ reducer.Effect) EffectResult {
		<-release
		return EffectResult{Status: reducer.EffectResultCompleted}
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	for i := range 6 {
		l.effectLedger.Record(noopTestEffect("e"+strconv.Itoa(i), "o"+strconv.Itoa(i)))
	}
	if err := l.drainEffects(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := len(l.effectLedger.InFlight()); got != effectMaxConcurrent {
		t.Fatalf("%d effects running, want %d", got, effectMaxConcurrent)
	}
	close(release)
	l.effectExecutor().wg.Wait()
	pumpEffects(t, l, 3)
	if got := countLedgerStatus(l, reducer.EffectLedgerDone); got != 6 {
		t.Fatalf("%d effects done, want 6", got)
	}
}

func TestEffectExecutorRetriesWithBackoffAndStopsAtCap(t *testing.T) {
	l, clock := newEffectTestLoop(t)
	var calls atomic.Int32
	handler := func(context.Context, reducer.Effect) EffectResult {
		calls.Add(1)
		return EffectResult{Status: reducer.EffectResultFailed, Err: errors.New("boom")}
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", "o1"))
	l.effectLedger.Record(noopTestEffect("e2", "o1"))

	// Each failed attempt but the last waits double the one before.
	wantDelays := []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second, 240 * time.Second}[:effectMaxAttempts-1]
	for attempt, delay := range wantDelays {
		pumpEffects(t, l, 2)
		if got := calls.Load(); got != int32(attempt+1) {
			t.Fatalf("attempt %d: handler ran %d times", attempt+1, got)
		}
		record := ledgerRecord(t, l, "e1")
		if record.Status != reducer.EffectLedgerPending || !record.RetryAt.Equal(clock.Now().Add(delay)) {
			t.Fatalf("attempt %d: record = %+v, want pending with retry in %s", attempt+1, record, delay)
		}
		if record.Result == nil || record.Result.Error != "boom" {
			t.Fatalf("attempt %d: result = %+v", attempt+1, record.Result)
		}
		// The next effect for the same order waits behind the retry.
		if got := ledgerRecord(t, l, "e2").Attempts; got != 0 {
			t.Fatalf("attempt %d: later effect for the order started", attempt+1)
		}
		clock.Advance(delay - time.Second)
		pumpEffects(t, l, 1)
		if got := calls.Load(); got != int32(attempt+1) {
			t.Fatalf("attempt %d: retried before backoff elapsed", attempt+1)
		}
		clock.Advance(time.Second)
	}

	pumpEffects(t, l, 2)
	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerFailed || record.Attempts != effectMaxAttempts {
		t.Fatalf("record = %+v, want failed after %d attempts", record, effectMaxAttempts)
	}
	if record.Result == nil || record.Result.Status != reducer.EffectResultFailed {
		t.Fatalf("final result = %+v", record.Result)
	}

	clock.Advance(time.Hour)
	pumpEffects(t, l, 3)
	if got := ledgerRecord(t, l, "e1").Attempts; got != effectMaxAttempts {
		t.Fatalf("failed effect ran again: %d attempts", got)
	}

	snapshot, err := reducer.ReadSnapshot(l.canonicalSnapshotPath())
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if snapshot.EffectLedger[0].Status != reducer.EffectLedgerFailed {
		t.Fatalf("snapshot shows %s, want failed", snapshot.EffectLedger[0].Status)
	}
}

func TestEffectExecutorAppliesFollowUpAfterCompletion(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	followPayload, err := json.Marshal(map[string]any{"mode": "manual", "requested_by": "effect"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	handler := func(context.Context, reducer.Effect) EffectResult {
		return EffectResult{
			Status:   reducer.EffectResultCompleted,
			Payload:  json.RawMessage(`{"ok":true}`),
			FollowUp: &ingest.StateEvent{Type: string(ingest.EventModeChanged), Payload: followPayload},
		}
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", "o1"))
	before := l.eventCounter.Load()

	pumpEffects(t, l, 3)

	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerDone || string(record.Result.Payload) != `{"ok":true}` {
		t.Fatalf("record = %+v", record)
	}
	if l.canonical.Mode != state.RunModeManual {
		t.Fatalf("follow-up not applied: mode = %q", l.canonical.Mode)
	}
	// effect_completed takes event ID before+1; the follow-up comes next.
	if got, want := l.canonical.LastEventID, strconv.FormatUint(before+2, 10); got != want {
		t.Fatalf("last event id = %s, want %s (follow-up applied right after effect_completed)", got, want)
	}
	if n := len(l.canonical.ModeTransitions); n != 1 || l.canonical.ModeTransitions[0].Epoch != l.canonical.ModeEpoch {
		t.Fatalf("mode transitions = %+v", l.canonical.ModeTransitions)
	}
}

func TestEffectExecutorWakesLoopOnResult(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	wake := make(chan struct{}, 1)
	l.setEffectWake(wake)
	var calls atomic.Int32
	if err := l.registerEffectHandler(reducer.EffectNoopTest, countingHandler(&calls)); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", ""))
	if err := l.drainEffects(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}
	select {
	case <-wake:
	case <-time.After(5 * time.Second):
		t.Fatal("loop was not woken after the effect finished")
	}
	pumpEffects(t, l, 1)
	if got := ledgerRecord(t, l, "e1").Status; got != reducer.EffectLedgerDone {
		t.Fatalf("status = %s, want done", got)
	}
}

func TestEffectExecutorRecoversHandlerPanic(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	if err := l.registerEffectHandler(reducer.EffectNoopTest, func(context.Context, reducer.Effect) EffectResult {
		panic("kaboom")
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", ""))
	pumpEffects(t, l, 2)
	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerPending || record.Result == nil || record.Result.Error == "" {
		t.Fatalf("record after panic = %+v, want pending retry with error", record)
	}
}

func TestEffectRetryAt(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		attempts int
		want     time.Duration
	}{{1, 30 * time.Second}, {2, time.Minute}, {3, 2 * time.Minute}, {4, 4 * time.Minute}}
	for _, tc := range cases {
		if tc.attempts >= effectMaxAttempts {
			continue
		}
		if got := effectRetryAt(tc.attempts, now); !got.Equal(now.Add(tc.want)) {
			t.Fatalf("attempts=%d: retry at %s, want +%s", tc.attempts, got, tc.want)
		}
	}
	if got := effectRetryAt(effectMaxAttempts, now); !got.IsZero() {
		t.Fatalf("attempts=%d: retry at %s, want none", effectMaxAttempts, got)
	}
}

func TestEffectExecutorSurvivesRejectedFollowUp(t *testing.T) {
	cases := []struct {
		name     string
		followUp ingest.StateEvent
	}{
		{"unregistered type", ingest.StateEvent{Type: "not_a_registered_event", Payload: json.RawMessage(`{}`)}},
		{"invalid JSON payload", ingest.StateEvent{Type: string(ingest.EventModeChanged), Payload: json.RawMessage(`{"mode":`)}},
		{"payload the reducer rejects", ingest.StateEvent{Type: string(ingest.EventModeChanged), Payload: json.RawMessage(`{"mode":5}`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logger, logs := newTestLogger()
			l := newTestLoop(t, logger).loop
			if err := l.ensureCanonicalLoaded(); err != nil {
				t.Fatalf("load canonical: %v", err)
			}
			var calls atomic.Int32
			handler := func(_ context.Context, effect reducer.Effect) EffectResult {
				calls.Add(1)
				result := EffectResult{Status: reducer.EffectResultCompleted}
				if effect.EffectID == "e1" {
					followUp := tc.followUp
					result.FollowUp = &followUp
				}
				return result
			}
			if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
				t.Fatalf("register: %v", err)
			}
			l.effectLedger.Record(noopTestEffect("e1", "o1"))
			l.effectLedger.Record(noopTestEffect("e2", "o1"))
			modeBefore := l.canonical.Mode

			// pumpEffects fails the test if drainEffects returns an error.
			pumpEffects(t, l, 4)

			if got := calls.Load(); got != 2 {
				t.Fatalf("handler ran %d times, want 2", got)
			}
			for _, id := range []string{"e1", "e2"} {
				if got := ledgerRecord(t, l, id).Status; got != reducer.EffectLedgerDone {
					t.Fatalf("%s status = %s, want done", id, got)
				}
			}
			if l.canonical.Mode != modeBefore {
				t.Fatalf("rejected follow-up changed mode to %q", l.canonical.Mode)
			}
			entry, ok := logs.findEntry("effect follow-up event rejected")
			if !ok {
				t.Fatal("no warning logged for the rejected follow-up")
			}
			if entry.Level != slog.LevelWarn || entry.Attrs["effect_id"] != "e1" || entry.Attrs["type"] != string(reducer.EffectNoopTest) || entry.Attrs["error"] == nil {
				t.Fatalf("warning = %+v, want effect_id, kind and error", entry)
			}
		})
	}
}

func TestShutdownAndDrainWaitsForEffectHandlers(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	var finished atomic.Bool
	if err := l.registerEffectHandler(reducer.EffectNoopTest, func(context.Context, reducer.Effect) EffectResult {
		time.Sleep(50 * time.Millisecond)
		finished.Store(true)
		return EffectResult{Status: reducer.EffectResultCompleted}
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", ""))
	if err := l.drainEffects(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}

	l.shutdownAndDrain()

	if !finished.Load() {
		t.Fatal("shutdownAndDrain returned before the effect handler finished")
	}
}

func TestWaitForEffectsLeavesSlowHandlerForRestore(t *testing.T) {
	logger, logs := newTestLogger()
	l := newTestLoop(t, logger).loop
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	if err := l.registerEffectHandler(reducer.EffectNoopTest, func(context.Context, reducer.Effect) EffectResult {
		<-release
		return EffectResult{Status: reducer.EffectResultCompleted}
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", "o1"))
	if err := l.drainEffects(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}

	start := time.Now()
	if l.waitForEffects(50 * time.Millisecond) {
		t.Fatal("waitForEffects reported success while the handler is still running")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("waitForEffects took %s, want about the deadline", elapsed)
	}
	if !logs.hasMessage("shutdown effect handlers deadline exceeded; restore will requeue them") {
		t.Fatal("missed deadline was not logged")
	}

	// The persisted checkpoint still shows the effect running; a restart
	// requeues it.
	snapshot, err := reducer.ReadSnapshot(l.canonicalSnapshotPath())
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if len(snapshot.EffectLedger) != 1 || snapshot.EffectLedger[0].Status != reducer.EffectLedgerRunning {
		t.Fatalf("persisted ledger = %+v, want one running record", snapshot.EffectLedger)
	}
	restored := restoreEffectLedger(snapshot.EffectLedger)
	if pending := restored.Pending(); len(pending) != 1 || pending[0].EffectID != "e1" {
		t.Fatalf("restored pending = %+v, want e1 requeued", pending)
	}
}
