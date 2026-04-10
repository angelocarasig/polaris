package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
)

const (
	// effectMaxConcurrent caps effects running at once across all orders.
	effectMaxConcurrent = 4
	// effectMaxAttempts is the attempt count after which a failing effect
	// stays failed.
	effectMaxAttempts = 5
	// effectRetryBase is the delay before the first retry; each later retry
	// doubles it.
	effectRetryBase = 30 * time.Second
	// effectLedgerKeep is how many done or failed records the ledger keeps.
	effectLedgerKeep = 200
)

// EffectHandler performs one effect. It runs off the main goroutine and must
// not touch loop state. Handlers must be idempotent against external state:
// an effect left running by a crash runs again after restore.
type EffectHandler func(ctx context.Context, effect reducer.Effect) EffectResult

// EffectResult is a handler's outcome. The executor applies it on the main
// goroutine as an effect_completed or effect_failed event, followed by
// FollowUp (if any) after a completion. Only FollowUp's Type and Payload are
// used: its ID, Source and Timestamp are replaced when the loop re-emits it.
// A follow-up the reducer would reject is logged and dropped.
type EffectResult struct {
	EffectID string
	Status   reducer.EffectResultStatus
	Payload  json.RawMessage
	FollowUp *ingest.StateEvent
	Err      error
}

// effectExecutor runs pending ledger effects of registered kinds. All of its
// methods except the worker goroutine run on the loop's main goroutine.
type effectExecutor struct {
	handlers map[reducer.EffectType]EffectHandler
	// results is buffered to effectMaxConcurrent. At most that many effects
	// run at once and each sends one result, so workers never block.
	results chan EffectResult
	// running holds the IDs of effects started by this executor whose
	// results have not been applied yet.
	running map[string]struct{}
	wg      sync.WaitGroup

	wakeMu sync.Mutex
	wake   chan<- struct{}
}

func newEffectExecutor() *effectExecutor {
	return &effectExecutor{
		handlers: map[reducer.EffectType]EffectHandler{},
		results:  make(chan EffectResult, effectMaxConcurrent),
		running:  map[string]struct{}{},
	}
}

func (l *Loop) effectExecutor() *effectExecutor {
	if l.effects == nil {
		l.effects = newEffectExecutor()
	}
	return l.effects
}

// registerEffectHandler registers handler for kind. Legacy kinds cannot be
// registered: the loop performs them imperatively.
func (l *Loop) registerEffectHandler(kind reducer.EffectType, handler EffectHandler) error {
	if reducer.IsLegacyEffectType(kind) {
		return fmt.Errorf("effect kind %q is legacy and never executed", kind)
	}
	if strings.TrimSpace(string(kind)) == "" || handler == nil {
		return errors.New("effect handler registration needs a kind and a handler")
	}
	l.effectExecutor().handlers[kind] = handler
	return nil
}

// setEffectWake sets the channel used to wake the loop when a result is ready.
func (l *Loop) setEffectWake(ch chan<- struct{}) {
	e := l.effectExecutor()
	e.wakeMu.Lock()
	e.wake = ch
	e.wakeMu.Unlock()
}

func (e *effectExecutor) notify() {
	e.wakeMu.Lock()
	ch := e.wake
	e.wakeMu.Unlock()
	if ch != nil {
		enqueueRuntimeCycle(ch)
	}
}

// drainEffects applies finished effect results, compacts the ledger, then
// starts the pending effects that are eligible to run.
func (l *Loop) drainEffects(ctx context.Context) error {
	if err := l.applyEffectResults(); err != nil {
		return err
	}
	if l.effectLedger == nil {
		l.effectLedger = reducer.NewEffectLedger()
	}
	if l.effectLedger.Compact(effectLedgerKeep) > 0 {
		if err := l.persistCanonicalCheckpoint(); err != nil {
			return fmt.Errorf("effect ledger compaction persistence failed: %w", err)
		}
	}
	return l.startEffects(ctx)
}

func (l *Loop) applyEffectResults() error {
	e := l.effectExecutor()
	for {
		select {
		case result := <-e.results:
			delete(e.running, result.EffectID)
			if err := l.applyEffectResult(result); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

func (l *Loop) applyEffectResult(result EffectResult) error {
	if l.effectLedger == nil {
		return nil
	}
	record, ok := l.effectLedger.Get(result.EffectID)
	if !ok || record.Status != reducer.EffectLedgerRunning {
		return nil
	}

	if result.Err == nil && result.Status == reducer.EffectResultCompleted {
		if err := l.emitEventChecked(ingest.EventEffectCompleted, reducer.EffectCompletedPayload{
			EffectID: result.EffectID,
			Payload:  result.Payload,
		}); err != nil {
			return err
		}
		if result.FollowUp == nil {
			return nil
		}
		// A bad follow-up is the handler's bug, not the loop's: the effect
		// itself completed, so warn and keep going. Only checkpoint
		// persistence failures from the emit below stay hard errors.
		if err := l.checkFollowUp(*result.FollowUp); err != nil {
			l.logger.Warn("effect follow-up event rejected",
				"effect_id", result.EffectID,
				"type", string(record.Effect.Type),
				"follow_up_type", result.FollowUp.Type,
				"error", err,
			)
			return nil
		}
		return l.emitEventChecked(ingest.EventType(result.FollowUp.Type), result.FollowUp.Payload)
	}

	errText := "effect handler failed"
	if result.Err != nil {
		errText = result.Err.Error()
	}
	l.logger.Warn("effect failed", "effect_id", result.EffectID, "type", string(record.Effect.Type), "attempt", record.Attempts, "error", errText)
	return l.emitEventChecked(ingest.EventEffectFailed, reducer.EffectFailedPayload{
		EffectID: result.EffectID,
		Error:    errText,
		RetryAt:  effectRetryAt(record.Attempts, timeNowUTC(l.deps.Now)),
	})
}

// checkFollowUp reports whether a follow-up event would be rejected: an
// unregistered type (which the reducer would silently ignore), a payload that
// isn't JSON, or a payload the reducer refuses. The reducer is pure, so a dry
// run against the current state predicts the real apply.
func (l *Loop) checkFollowUp(followUp ingest.StateEvent) error {
	eventType := ingest.EventType(followUp.Type)
	if !ingest.IsKnownEventType(eventType) {
		return fmt.Errorf("unregistered event type %q", followUp.Type)
	}
	if !json.Valid(followUp.Payload) {
		return fmt.Errorf("payload is not valid JSON")
	}
	probe := ingest.StateEvent{
		ID:        ingest.EventID(l.eventCounter.Load() + 1),
		Source:    string(ingest.SourceInternal),
		Type:      followUp.Type,
		Timestamp: timeNowUTC(l.deps.Now),
		Payload:   followUp.Payload,
	}
	if _, _, err := reducer.Reduce(l.canonical, probe); err != nil {
		return err
	}
	return nil
}

// waitForEffects waits up to timeout for running effect handlers to return.
// It reports whether they all did. Handlers that miss the deadline stay
// running in the ledger, and restore requeues them on the next start.
func (l *Loop) waitForEffects(timeout time.Duration) bool {
	if l.effects == nil {
		return true
	}
	done := make(chan struct{})
	go func() {
		l.effects.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		l.logger.Warn("shutdown effect handlers deadline exceeded; restore will requeue them",
			"timeout", timeout,
			"running_effects", len(l.effects.running),
		)
		return false
	}
}

// effectRetryAt returns when the next attempt may start after attempts failed
// attempts, or the zero time once the attempt cap is reached.
func effectRetryAt(attempts int, now time.Time) time.Time {
	if attempts >= effectMaxAttempts {
		return time.Time{}
	}
	if attempts < 1 {
		attempts = 1
	}
	return now.Add(effectRetryBase << (attempts - 1))
}

// startEffects starts eligible pending effects. Effects that share an order
// run one at a time in ledger order: only the first unfinished effect of an
// order can start, and only once its retry time has passed.
func (l *Loop) startEffects(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	e := l.effectExecutor()
	if len(e.handlers) == 0 {
		return nil
	}
	now := timeNowUTC(l.deps.Now)
	claimed := map[string]struct{}{}
	for _, record := range l.effectLedger.All() {
		if record.Status == reducer.EffectLedgerDone || record.Status == reducer.EffectLedgerFailed {
			continue
		}
		key := effectOrderKey(record.Effect)
		if _, taken := claimed[key]; taken {
			continue
		}
		claimed[key] = struct{}{}
		if record.Status != reducer.EffectLedgerPending {
			continue
		}
		handler, ok := e.handlers[record.Effect.Type]
		if !ok {
			continue
		}
		if !record.RetryAt.IsZero() && now.Before(record.RetryAt) {
			continue
		}
		if len(e.running) >= effectMaxConcurrent {
			return nil
		}
		if err := l.effectLedger.MarkRunning(record.EffectID); err != nil {
			return fmt.Errorf("start effect: %w", err)
		}
		if err := l.persistCanonicalCheckpoint(); err != nil {
			return fmt.Errorf("effect start persistence failed: %w", err)
		}
		e.running[record.EffectID] = struct{}{}
		e.wg.Add(1)
		go e.run(ctx, handler, record.Effect)
	}
	return nil
}

func (e *effectExecutor) run(ctx context.Context, handler EffectHandler, effect reducer.Effect) {
	defer e.wg.Done()
	result := callEffectHandler(ctx, handler, effect)
	result.EffectID = effect.EffectID
	e.results <- result
	e.notify()
}

func callEffectHandler(ctx context.Context, handler EffectHandler, effect reducer.Effect) (result EffectResult) {
	defer func() {
		if r := recover(); r != nil {
			result = EffectResult{Status: reducer.EffectResultFailed, Err: fmt.Errorf("effect handler panicked: %v", r)}
		}
	}()
	return handler(ctx, effect)
}

// effectOrderKey groups effects that must run one at a time. Effects without
// an order_id are independent of each other.
func effectOrderKey(effect reducer.Effect) string {
	var payload struct {
		OrderID string `json:"order_id"`
	}
	if len(effect.Payload) > 0 {
		_ = json.Unmarshal(effect.Payload, &payload)
	}
	if orderID := strings.TrimSpace(payload.OrderID); orderID != "" {
		return "order:" + orderID
	}
	return "effect:" + effect.EffectID
}
