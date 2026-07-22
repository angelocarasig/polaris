package reducer

import (
	"fmt"
	"sync"
	"time"
)

// EffectLedger tracks effect lifecycle transitions for retry/idempotency.
type EffectLedger struct {
	mu      sync.RWMutex
	records map[string]EffectLedgerRecord
	order   []string
}

// NewEffectLedger creates an empty effect ledger.
func NewEffectLedger() *EffectLedger {
	return &EffectLedger{
		records: make(map[string]EffectLedgerRecord),
		order:   []string{},
	}
}

// Record adds a new effect as pending. Existing effect IDs are preserved.
//
// Legacy effect kinds (see IsLegacyEffectType) are recorded as done with a
// deferred result: the loop performs them imperatively, so the executor must
// never run them.
func (l *EffectLedger) Record(effect Effect) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.records == nil {
		l.records = make(map[string]EffectLedgerRecord)
	}
	if _, exists := l.records[effect.EffectID]; exists {
		return
	}

	record := EffectLedgerRecord{
		EffectID: effect.EffectID,
		Effect:   effect,
		Status:   EffectLedgerPending,
	}
	if IsLegacyEffectType(effect.Type) {
		markDeferred(&record)
	}
	l.records[effect.EffectID] = record
	l.order = append(l.order, effect.EffectID)
}

func markDeferred(record *EffectLedgerRecord) {
	record.Status = EffectLedgerDone
	record.RetryAt = time.Time{}
	record.Result = &EffectResult{
		EffectID:  record.EffectID,
		Status:    EffectResultDeferred,
		Timestamp: record.Effect.CreatedAt,
	}
}

// RestoreEffectLedger rebuilds a ledger from persisted records, keeping their
// attempts, timestamps and results. Records left running by a crash are
// requeued as pending, so effect handlers must be idempotent against external
// state. Legacy-kind records that were never finished are marked deferred.
func RestoreEffectLedger(records []EffectLedgerRecord) *EffectLedger {
	ledger := NewEffectLedger()
	for _, rec := range records {
		if _, exists := ledger.records[rec.EffectID]; exists || rec.EffectID == "" {
			continue
		}
		record := cloneLedgerRecord(rec)
		record.Effect.EffectID = record.EffectID
		switch record.Status {
		case EffectLedgerPending, EffectLedgerRunning, EffectLedgerDone, EffectLedgerFailed:
		default:
			record.Status = EffectLedgerPending
		}
		if IsLegacyEffectType(record.Effect.Type) && !record.Status.isTerminal() {
			markDeferred(&record)
		}
		ledger.records[record.EffectID] = record
		ledger.order = append(ledger.order, record.EffectID)
		if record.Status == EffectLedgerRunning {
			_ = ledger.Requeue(record.EffectID)
		}
	}
	return ledger
}

// Requeue moves a running effect back to pending so it runs again. It is used
// on restore, when a crash left the effect's outcome unknown.
func (l *EffectLedger) Requeue(effectID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status != EffectLedgerRunning {
		return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerPending)
	}
	record.Status = EffectLedgerPending
	record.RetryAt = time.Time{}
	l.records[effectID] = record
	return nil
}

// ScheduleRetry moves a running effect back to pending after a failed
// attempt. The executor does not start it again before retryAt.
func (l *EffectLedger) ScheduleRetry(effectID string, result EffectResult, retryAt time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status != EffectLedgerRunning {
		return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerPending)
	}
	resultCopy := cloneEffectResult(result)
	record.Status = EffectLedgerPending
	record.RetryAt = retryAt.UTC()
	record.Result = &resultCopy
	l.records[effectID] = record
	return nil
}

// Defer moves a running effect back to pending after an attempt a backoff
// refused (a tracker rate limit or outage), to start again at retryAt. The
// attempt is counted in Deferrals instead of Attempts, so waiting out a long
// backoff doesn't use up the effect's retries.
func (l *EffectLedger) Defer(effectID string, result EffectResult, retryAt time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status != EffectLedgerRunning {
		return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerPending)
	}
	resultCopy := cloneEffectResult(result)
	record.Status = EffectLedgerPending
	record.RetryAt = retryAt.UTC()
	record.Result = &resultCopy
	if record.Attempts > 0 {
		record.Attempts--
	}
	record.Deferrals++
	l.records[effectID] = record
	return nil
}

// Compact drops the oldest done or failed records so at most keep of them
// remain. Pending and running records are always kept. It returns the number
// of records dropped.
func (l *EffectLedger) Compact(keep int) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	if keep < 0 {
		keep = 0
	}
	terminal := 0
	for _, effectID := range l.order {
		if l.records[effectID].Status.isTerminal() {
			terminal++
		}
	}
	drop := terminal - keep
	if drop <= 0 {
		return 0
	}
	dropped := drop
	kept := make([]string, 0, len(l.order)-drop)
	for _, effectID := range l.order {
		if drop > 0 && l.records[effectID].Status.isTerminal() {
			delete(l.records, effectID)
			drop--
			continue
		}
		kept = append(kept, effectID)
	}
	l.order = kept
	return dropped
}

// Get returns a copy of one record.
func (l *EffectLedger) Get(effectID string) (EffectLedgerRecord, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	record, exists := l.records[effectID]
	if !exists {
		return EffectLedgerRecord{}, false
	}
	return cloneLedgerRecord(record), true
}

// MarkRunning transitions effect status to running.
func (l *EffectLedger) MarkRunning(effectID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status == EffectLedgerPending {
		record.Status = EffectLedgerRunning
		record.Attempts++
		record.LastAttemptAt = time.Now().UTC()
		l.records[effectID] = record
		return nil
	}
	return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerRunning)
}

// MarkDone transitions effect status to done and stores the final result.
func (l *EffectLedger) MarkDone(effectID string, result EffectResult) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status != EffectLedgerRunning {
		return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerDone)
	}

	resultCopy := cloneEffectResult(result)
	record.Status = EffectLedgerDone
	record.RetryAt = time.Time{}
	record.Result = &resultCopy
	if !result.Timestamp.IsZero() {
		record.LastAttemptAt = result.Timestamp
	}
	l.records[effectID] = record
	return nil
}

// MarkFailed transitions effect status to failed and stores the final result.
func (l *EffectLedger) MarkFailed(effectID string, result EffectResult) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.records[effectID]
	if !exists {
		return fmt.Errorf("effect record not found: %s", effectID)
	}
	if record.Status != EffectLedgerRunning {
		return fmt.Errorf("effect transition blocked: %s from %s to %s", effectID, record.Status, EffectLedgerFailed)
	}

	resultCopy := cloneEffectResult(result)
	record.Status = EffectLedgerFailed
	record.RetryAt = time.Time{}
	record.Result = &resultCopy
	if !result.Timestamp.IsZero() {
		record.LastAttemptAt = result.Timestamp
	}
	l.records[effectID] = record
	return nil
}

// Pending returns pending effects.
func (l *EffectLedger) Pending() []EffectLedgerRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]EffectLedgerRecord, 0, len(l.records))
	for _, effectID := range l.order {
		record := l.records[effectID]
		if record.Status == EffectLedgerPending {
			out = append(out, cloneLedgerRecord(record))
		}
	}
	return out
}

// InFlight returns running effects.
func (l *EffectLedger) InFlight() []EffectLedgerRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]EffectLedgerRecord, 0, len(l.records))
	for _, effectID := range l.order {
		record := l.records[effectID]
		if record.Status == EffectLedgerRunning {
			out = append(out, cloneLedgerRecord(record))
		}
	}
	return out
}

// All returns every record in insertion order.
func (l *EffectLedger) All() []EffectLedgerRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]EffectLedgerRecord, 0, len(l.records))
	for _, effectID := range l.order {
		record := l.records[effectID]
		out = append(out, cloneLedgerRecord(record))
	}
	return out
}

func cloneLedgerRecord(in EffectLedgerRecord) EffectLedgerRecord {
	out := in
	if in.Result != nil {
		resultCopy := cloneEffectResult(*in.Result)
		out.Result = &resultCopy
	}
	if in.Effect.Payload != nil {
		payloadCopy := append([]byte(nil), in.Effect.Payload...)
		out.Effect.Payload = payloadCopy
	}
	return out
}

func cloneEffectResult(in EffectResult) EffectResult {
	out := in
	if in.Payload != nil {
		out.Payload = append([]byte(nil), in.Payload...)
	}
	return out
}

func (s EffectLedgerStatus) isTerminal() bool {
	return s == EffectLedgerDone || s == EffectLedgerFailed
}
