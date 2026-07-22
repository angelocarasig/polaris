package reducer

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func noopEffect(id string) Effect {
	return Effect{EffectID: id, Type: EffectNoopTest, Payload: []byte(`{"order_id":"o1"}`)}
}

func TestEffectLedgerRecordsLegacyKindsAsDeferred(t *testing.T) {
	for _, kind := range []EffectType{EffectDispatch, EffectWriteProjection, EffectAck, EffectCleanup} {
		t.Run(string(kind), func(t *testing.T) {
			ledger := NewEffectLedger()
			ledger.Record(Effect{EffectID: "e1", Type: kind})

			record, ok := ledger.Get("e1")
			if !ok {
				t.Fatal("record missing")
			}
			if record.Status != EffectLedgerDone || record.Result == nil || record.Result.Status != EffectResultDeferred {
				t.Fatalf("legacy record = %+v, want done/deferred", record)
			}
			if len(ledger.Pending()) != 0 {
				t.Fatal("legacy effect must never be pending")
			}
		})
	}
}

func TestRestoreEffectLedgerRequeuesRunningAndKeepsAttempts(t *testing.T) {
	retryAt := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	records := []EffectLedgerRecord{
		{EffectID: "running", Effect: noopEffect("running"), Status: EffectLedgerRunning, Attempts: 3},
		{EffectID: "retry", Effect: noopEffect("retry"), Status: EffectLedgerPending, Attempts: 2, RetryAt: retryAt},
		{EffectID: "done", Effect: noopEffect("done"), Status: EffectLedgerDone, Attempts: 1},
		{EffectID: "legacy", Effect: Effect{EffectID: "legacy", Type: EffectAck}, Status: EffectLedgerPending},
	}

	ledger := RestoreEffectLedger(records)
	all := ledger.All()
	if len(all) != 4 {
		t.Fatalf("restored %d records, want 4", len(all))
	}
	if got := all[0]; got.Status != EffectLedgerPending || got.Attempts != 3 {
		t.Fatalf("running record restored as %+v, want pending with 3 attempts", got)
	}
	if got := all[1]; got.Status != EffectLedgerPending || got.Attempts != 2 || !got.RetryAt.Equal(retryAt) {
		t.Fatalf("retry record restored as %+v", got)
	}
	if got := all[2]; got.Status != EffectLedgerDone {
		t.Fatalf("done record restored as %+v", got)
	}
	if got := all[3]; got.Status != EffectLedgerDone || got.Result == nil || got.Result.Status != EffectResultDeferred {
		t.Fatalf("legacy record restored as %+v, want done/deferred", got)
	}
}

func TestEffectLedgerRequeueOnlyFromRunning(t *testing.T) {
	ledger := NewEffectLedger()
	ledger.Record(noopEffect("e1"))
	if err := ledger.Requeue("e1"); err == nil {
		t.Fatal("requeue of pending effect should fail")
	}
	if err := ledger.MarkRunning("e1"); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if err := ledger.Requeue("e1"); err != nil {
		t.Fatalf("requeue running: %v", err)
	}
	if len(ledger.Pending()) != 1 {
		t.Fatal("requeued effect should be pending")
	}
}

func TestEffectLedgerCompactKeepsNewestTerminalRecords(t *testing.T) {
	ledger := NewEffectLedger()
	for i := range 1000 {
		ledger.Record(Effect{EffectID: fmt.Sprintf("e%d", i), Type: EffectAck})
	}
	ledger.Record(noopEffect("pending"))

	if dropped := ledger.Compact(200); dropped != 800 {
		t.Fatalf("dropped %d records, want 800", dropped)
	}
	all := ledger.All()
	if len(all) != 201 {
		t.Fatalf("ledger holds %d records, want 201", len(all))
	}
	if all[0].EffectID != "e800" {
		t.Fatalf("oldest kept record = %s, want e800", all[0].EffectID)
	}
	if all[200].EffectID != "pending" || all[200].Status != EffectLedgerPending {
		t.Fatalf("pending record lost: %+v", all[200])
	}
	if dropped := ledger.Compact(200); dropped != 0 {
		t.Fatalf("second compaction dropped %d, want 0", dropped)
	}
}

func effectEvent(t *testing.T, id ingest.EventID, eventType ingest.EventType, payload any) ingest.StateEvent {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return ingest.StateEvent{ID: id, Type: string(eventType), Timestamp: fixtureTime(), Payload: raw}
}

func TestApplyLedgerEventCompletedMarksDone(t *testing.T) {
	ledger := NewEffectLedger()
	ledger.Record(noopEffect("e1"))
	if err := ledger.MarkRunning("e1"); err != nil {
		t.Fatalf("mark running: %v", err)
	}

	event := effectEvent(t, 7, ingest.EventEffectCompleted, EffectCompletedPayload{EffectID: "e1", Payload: json.RawMessage(`{"pr":1}`)})
	next, effects, err := Reduce(state.State{}, event)
	if err != nil || len(effects) != 0 || next.LastEventID != "7" {
		t.Fatalf("reduce effect_completed = (%q, %d effects, %v)", next.LastEventID, len(effects), err)
	}
	if err := ApplyLedgerEvent(ledger, event); err != nil {
		t.Fatalf("apply: %v", err)
	}
	record, _ := ledger.Get("e1")
	if record.Status != EffectLedgerDone || record.Result == nil || record.Result.Status != EffectResultCompleted || string(record.Result.Payload) != `{"pr":1}` {
		t.Fatalf("record = %+v", record)
	}

	// A duplicate result is a no-op.
	if err := ApplyLedgerEvent(ledger, event); err != nil {
		t.Fatalf("duplicate apply: %v", err)
	}
}

func TestApplyLedgerEventFailedRetriesOrStaysFailed(t *testing.T) {
	retryAt := fixtureTime().Add(30 * time.Second)
	ledger := NewEffectLedger()
	ledger.Record(noopEffect("e1"))
	if err := ledger.MarkRunning("e1"); err != nil {
		t.Fatalf("mark running: %v", err)
	}

	if err := ApplyLedgerEvent(ledger, effectEvent(t, 1, ingest.EventEffectFailed, EffectFailedPayload{EffectID: "e1", Error: "boom", RetryAt: retryAt})); err != nil {
		t.Fatalf("apply retry: %v", err)
	}
	record, _ := ledger.Get("e1")
	if record.Status != EffectLedgerPending || !record.RetryAt.Equal(retryAt) || record.Result == nil || record.Result.Error != "boom" {
		t.Fatalf("record after retryable failure = %+v", record)
	}

	if err := ledger.MarkRunning("e1"); err != nil {
		t.Fatalf("mark running again: %v", err)
	}
	if err := ApplyLedgerEvent(ledger, effectEvent(t, 2, ingest.EventEffectFailed, EffectFailedPayload{EffectID: "e1", Error: "boom"})); err != nil {
		t.Fatalf("apply final failure: %v", err)
	}
	record, _ = ledger.Get("e1")
	if record.Status != EffectLedgerFailed || record.Result == nil || record.Result.Status != EffectResultFailed {
		t.Fatalf("record after final failure = %+v", record)
	}
}

// TestApplyLedgerEventDeferredRefundsAttempt checks a deferred failure (a
// tracker backoff) retries at RetryAt and is counted in Deferrals, not
// Attempts, and a restore keeps that count.
func TestApplyLedgerEventDeferredRefundsAttempt(t *testing.T) {
	retryAt := fixtureTime().Add(time.Hour)
	ledger := NewEffectLedger()
	ledger.Record(noopEffect("e1"))
	for i := range 3 {
		if err := ledger.MarkRunning("e1"); err != nil {
			t.Fatalf("mark running: %v", err)
		}
		event := effectEvent(t, ingest.EventID(i+1), ingest.EventEffectFailed,
			EffectFailedPayload{EffectID: "e1", Error: "rate limited", RetryAt: retryAt, Deferred: true})
		if err := ApplyLedgerEvent(ledger, event); err != nil {
			t.Fatalf("apply deferral: %v", err)
		}
	}
	record, _ := ledger.Get("e1")
	if record.Status != EffectLedgerPending || !record.RetryAt.Equal(retryAt) || record.Attempts != 0 || record.Deferrals != 3 {
		t.Fatalf("record after deferrals = %+v, want pending, 0 attempts, 3 deferrals", record)
	}
	if got := RestoreEffectLedger(ledger.All()).All()[0]; got.Deferrals != 3 || got.Attempts != 0 {
		t.Fatalf("restored record = %+v, want the deferral count kept", got)
	}
}

func TestReduceEffectResultRequiresEffectID(t *testing.T) {
	for _, eventType := range []ingest.EventType{ingest.EventEffectCompleted, ingest.EventEffectFailed} {
		if _, _, err := Reduce(state.State{}, effectEvent(t, 1, eventType, map[string]any{})); err == nil {
			t.Fatalf("%s without effect_id should fail", eventType)
		}
	}
}
