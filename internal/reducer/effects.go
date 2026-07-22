package reducer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// EffectCompletedPayload is the payload of an effect_completed event.
type EffectCompletedPayload struct {
	EffectID string          `json:"effect_id"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

// EffectFailedPayload is the payload of an effect_failed event. A zero
// RetryAt means the effect has used its attempts and stays failed. OrderID
// (empty for an effect with no order) and Type name the failed effect, so
// the reducer can react to a terminal failure. Deferred marks an attempt a
// backoff outside the effect refused (a tracker rate limit or outage): it
// retries at RetryAt without using one of the effect's attempts.
type EffectFailedPayload struct {
	EffectID string     `json:"effect_id"`
	OrderID  string     `json:"order_id"`
	Type     EffectType `json:"type"`
	Error    string     `json:"error"`
	RetryAt  time.Time  `json:"retry_at"`
	Deferred bool       `json:"deferred"`
}

func reduceEffectCompleted(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload EffectCompletedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce effect_completed: %w", err)
	}
	if strings.TrimSpace(payload.EffectID) == "" {
		return current, nil, fmt.Errorf("reduce effect_completed: missing effect_id")
	}
	return withLastEventID(current, event), nil, nil
}

func reduceEffectFailed(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload EffectFailedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce effect_failed: %w", err)
	}
	if strings.TrimSpace(payload.EffectID) == "" {
		return current, nil, fmt.Errorf("reduce effect_failed: missing effect_id")
	}
	failed := recordReviewActionFailure(recordPublishFailure(current, payload), payload)
	next, effects, err := recordRebaseFailure(failed, payload, event)
	if err != nil {
		return current, nil, err
	}
	return withLastEventID(next, event), effects, nil
}

func withLastEventID(current state.State, event ingest.StateEvent) state.State {
	next := current.Clone()
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next
}

// ApplyLedgerEvent applies the ledger transition carried by an effect result
// event. Call it after Reduce accepts the event. Other event types are
// ignored. A result for an effect that is missing or not running is a no-op,
// so a result applies at most once.
func ApplyLedgerEvent(ledger *EffectLedger, event ingest.StateEvent) error {
	if ledger == nil {
		return nil
	}
	switch ingest.EventType(event.Type) {
	case ingest.EventEffectCompleted:
		var payload EffectCompletedPayload
		if err := decodeEventPayload(event, &payload); err != nil {
			return fmt.Errorf("apply effect_completed: %w", err)
		}
		if !ledgerRecordRunning(ledger, payload.EffectID) {
			return nil
		}
		return ledger.MarkDone(payload.EffectID, EffectResult{
			EffectID:  payload.EffectID,
			Status:    EffectResultCompleted,
			Timestamp: event.Timestamp,
			Payload:   payload.Payload,
		})
	case ingest.EventEffectFailed:
		var payload EffectFailedPayload
		if err := decodeEventPayload(event, &payload); err != nil {
			return fmt.Errorf("apply effect_failed: %w", err)
		}
		if !ledgerRecordRunning(ledger, payload.EffectID) {
			return nil
		}
		result := EffectResult{
			EffectID:  payload.EffectID,
			Status:    EffectResultFailed,
			Error:     payload.Error,
			Timestamp: event.Timestamp,
		}
		switch {
		case payload.RetryAt.IsZero():
		case payload.Deferred:
			return ledger.Defer(payload.EffectID, result, payload.RetryAt)
		default:
			return ledger.ScheduleRetry(payload.EffectID, result, payload.RetryAt)
		}
		return ledger.MarkFailed(payload.EffectID, result)
	default:
		return nil
	}
}

func ledgerRecordRunning(ledger *EffectLedger, effectID string) bool {
	record, ok := ledger.Get(effectID)
	return ok && record.Status == EffectLedgerRunning
}
