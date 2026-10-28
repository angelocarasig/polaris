package loop

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/tracker/linear"
)

func typedTestEffect(id, orderID string, kind reducer.EffectType) reducer.Effect {
	return reducer.Effect{EffectID: id, Type: kind, Payload: []byte(fmt.Sprintf(`{"order_id":%q}`, orderID))}
}

// TestEffectExecutorDefersTrackerBackoff checks an effect refused by a
// tracker backoff retries at the tracker's own retry time, not on the 30s·2^n
// schedule, and waiting it out uses none of the effect's attempts: gate 54's
// hour-long Linear rate limit would otherwise fail tracker_workpad for good
// within minutes.
func TestEffectExecutorDefersTrackerBackoff(t *testing.T) {
	for name, backoff := range map[string]func(time.Time) error{
		"rate limit": func(at time.Time) error { return tracker.ErrRateLimited{RetryAt: at} },
		"outage": func(at time.Time) error {
			return fmt.Errorf("upsert workpad: %w", &linear.UnavailableError{RetryAt: at, Err: errors.New("HTTP 502")})
		},
	} {
		t.Run(name, func(t *testing.T) {
			l, clock := newEffectTestLoop(t)
			const refusals = effectMaxAttempts + 2
			var calls atomic.Int32
			handler := func(context.Context, reducer.Effect) EffectResult {
				if calls.Add(1) <= refusals {
					return EffectResult{Status: reducer.EffectResultFailed, Err: backoff(clock.Now().Add(time.Hour))}
				}
				return EffectResult{Status: reducer.EffectResultCompleted}
			}
			if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
				t.Fatalf("register: %v", err)
			}
			l.effectLedger.Record(noopTestEffect("e1", "o1"))

			for refusal := 1; refusal <= refusals; refusal++ {
				pumpEffects(t, l, 2)
				record := ledgerRecord(t, l, "e1")
				want := clock.Now().Add(time.Hour)
				if record.Status != reducer.EffectLedgerPending || !record.RetryAt.Equal(want) {
					t.Fatalf("refusal %d: record = %+v, want pending until %s", refusal, record, want)
				}
				if record.Attempts != 0 || record.Deferrals != refusal {
					t.Fatalf("refusal %d: attempts %d, deferrals %d; want 0 and %d", refusal, record.Attempts, record.Deferrals, refusal)
				}
				clock.Advance(time.Hour - time.Second)
				pumpEffects(t, l, 1)
				if got := calls.Load(); got != int32(refusal) {
					t.Fatalf("refusal %d: retried before the tracker's retry time (%d calls)", refusal, got)
				}
				clock.Advance(time.Second)
			}
			pumpEffects(t, l, 2)
			record := ledgerRecord(t, l, "e1")
			if record.Status != reducer.EffectLedgerDone || record.Attempts != 1 {
				t.Fatalf("record = %+v, want done on its first counted attempt", record)
			}
		})
	}
}

// TestEffectExecutorDoesNotRetryAFinalFailure: an effect that failed in a
// way another attempt cannot change, such as a PR body over GitHub's
// limit, fails for good on its first attempt instead of retrying.
func TestEffectExecutorDoesNotRetryAFinalFailure(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	var calls atomic.Int32
	handler := func(context.Context, reducer.Effect) EffectResult {
		calls.Add(1)
		return effectFailedForGood(errors.New("PR body too long"))
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger.Record(noopTestEffect("e1", "o1"))
	pumpEffects(t, l, 2)
	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerFailed || !record.RetryAt.IsZero() || calls.Load() != 1 {
		t.Fatalf("record = %+v after %d calls, want failed for good after 1", record, calls.Load())
	}
}

// TestEffectExecutorCapsTrackerDeferrals checks a tracker that keeps backing
// off eventually counts against the attempts like any failure, so an
// effect can't wait forever.
func TestEffectExecutorCapsTrackerDeferrals(t *testing.T) {
	l, clock := newEffectTestLoop(t)
	handler := func(context.Context, reducer.Effect) EffectResult {
		return EffectResult{Status: reducer.EffectResultFailed, Err: tracker.ErrRateLimited{RetryAt: clock.Now().Add(time.Hour)}}
	}
	if err := l.registerEffectHandler(reducer.EffectNoopTest, handler); err != nil {
		t.Fatalf("register: %v", err)
	}
	l.effectLedger = reducer.RestoreEffectLedger([]reducer.EffectLedgerRecord{{
		EffectID:  "e1",
		Effect:    noopTestEffect("e1", "o1"),
		Status:    reducer.EffectLedgerPending,
		Deferrals: effectMaxDeferrals,
	}})

	pumpEffects(t, l, 2)
	record := ledgerRecord(t, l, "e1")
	if want := clock.Now().Add(effectRetryBase); !record.RetryAt.Equal(want) || record.Attempts != 1 || record.Deferrals != effectMaxDeferrals {
		t.Fatalf("record = %+v, want an ordinary retry at %s after 1 attempt", record, want)
	}
}

// TestEffectExecutorBackoffNeedsRetryTime checks only a tracker backoff
// defers: any other failure keeps the ordinary retry schedule.
func TestEffectExecutorBackoffNeedsRetryTime(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	record := reducer.EffectLedgerRecord{Attempts: 1}
	for name, err := range map[string]error{
		"plain":           errors.New("boom"),
		"no retry time":   tracker.ErrRateLimited{},
		"unauthorized":    tracker.ErrUnauthorized,
		"nil":             nil,
		"wrapped plain":   fmt.Errorf("x: %w", errors.New("y")),
		"github 404-ish":  errors.New("gh: Not Found (HTTP 404)"),
		"tracker missing": tracker.ErrNotFound,
	} {
		if until, ok := effectBackoffUntil(record, err, now); ok {
			t.Errorf("%s: deferred until %s, want an ordinary retry", name, until)
		}
	}
	// A retry time already past still waits a moment, so it can't spin.
	until, ok := effectBackoffUntil(record, tracker.ErrRateLimited{RetryAt: now.Add(-time.Minute)}, now)
	if !ok || !until.Equal(now.Add(effectBackoffMin)) {
		t.Fatalf("past retry time: %s, %v; want %s", until, ok, now.Add(effectBackoffMin))
	}
}

// TestEffectExecutorTrackerLaneDoesNotBlockDelivery checks an order's
// tracker and delivery effects run in separate lanes: a tracker_workpad
// waiting out a rate limit doesn't hold up the publish_pr planned after it
// (gate 54's stale ALE-7 PR body), and a failing publish doesn't hold up the
// tracker. Each lane still runs in ledger order.
func TestEffectExecutorTrackerLaneDoesNotBlockDelivery(t *testing.T) {
	l, clock := newEffectTestLoop(t)
	var (
		mu        sync.Mutex
		ran       []string
		limited   atomic.Bool
		ghFailing atomic.Bool
	)
	limited.Store(true)
	ghFailing.Store(true)
	record := func(effect reducer.Effect) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, effect.EffectID)
	}
	trackerHandler := func(_ context.Context, effect reducer.Effect) EffectResult {
		record(effect)
		if limited.Load() {
			return EffectResult{Status: reducer.EffectResultFailed, Err: tracker.ErrRateLimited{RetryAt: clock.Now().Add(time.Hour)}}
		}
		return EffectResult{Status: reducer.EffectResultCompleted}
	}
	deliveryHandler := func(_ context.Context, effect reducer.Effect) EffectResult {
		record(effect)
		if effect.EffectID == "o2-publish" && ghFailing.Load() {
			return EffectResult{Status: reducer.EffectResultFailed, Err: errors.New("gh: HTTP 502")}
		}
		return EffectResult{Status: reducer.EffectResultCompleted}
	}
	for kind, handler := range map[reducer.EffectType]EffectHandler{
		reducer.EffectTrackerWorkpad:    trackerHandler,
		reducer.EffectTrackerTransition: trackerHandler,
		reducer.EffectPublishPR:         deliveryHandler,
		reducer.EffectPushBranch:        deliveryHandler,
	} {
		if err := l.registerEffectHandler(kind, handler); err != nil {
			t.Fatalf("register %s: %v", kind, err)
		}
	}
	// o1: reviewReady's workpad then publish, then a transition queued
	// behind the workpad. o2: a publish that fails, then a workpad.
	l.effectLedger.Record(typedTestEffect("o1-workpad", "o1", reducer.EffectTrackerWorkpad))
	l.effectLedger.Record(typedTestEffect("o1-publish", "o1", reducer.EffectPublishPR))
	l.effectLedger.Record(typedTestEffect("o1-transition", "o1", reducer.EffectTrackerTransition))
	l.effectLedger.Record(typedTestEffect("o1-push", "o1", reducer.EffectPushBranch))
	l.effectLedger.Record(typedTestEffect("o2-publish", "o2", reducer.EffectPublishPR))
	l.effectLedger.Record(typedTestEffect("o2-workpad", "o2", reducer.EffectTrackerWorkpad))

	pumpEffects(t, l, 3)
	for id, want := range map[string]reducer.EffectLedgerStatus{
		"o1-workpad":    reducer.EffectLedgerPending, // deferred for the rate limit
		"o1-publish":    reducer.EffectLedgerDone,    // not blocked by it
		"o1-transition": reducer.EffectLedgerPending, // behind the workpad in its lane
		"o1-push":       reducer.EffectLedgerDone,
		"o2-publish":    reducer.EffectLedgerPending, // retrying
		"o2-workpad":    reducer.EffectLedgerPending, // ran, deferred: not blocked by the publish
	} {
		if got := ledgerRecord(t, l, id); got.Status != want {
			t.Errorf("%s = %s, want %s", id, got.Status, want)
		}
	}
	if got := ledgerRecord(t, l, "o1-transition").Deferrals + ledgerRecord(t, l, "o1-transition").Attempts; got != 0 {
		t.Errorf("o1-transition started %d times while the workpad ahead of it waited", got)
	}
	if got := ledgerRecord(t, l, "o2-workpad").Deferrals; got != 1 {
		t.Errorf("o2-workpad deferrals = %d, want 1: it should run beside the failing publish", got)
	}
	// The lanes run concurrently, so which handler is entered first across
	// lanes is up to the scheduler; only order within a lane is checked, below.

	limited.Store(false)
	ghFailing.Store(false)
	clock.Advance(time.Hour)
	pumpEffects(t, l, 4)
	for _, id := range []string{"o1-workpad", "o1-transition", "o2-publish", "o2-workpad"} {
		if got := ledgerRecord(t, l, id); got.Status != reducer.EffectLedgerDone {
			t.Errorf("%s = %s after the rate limit, want done", id, got.Status)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	workpad, transition := -1, -1
	for i, id := range ran {
		switch id {
		case "o1-workpad":
			workpad = i
		case "o1-transition":
			transition = i
		}
	}
	if transition < workpad {
		t.Errorf("o1 tracker effects ran as %v, want the workpad before the transition", ran)
	}
}
