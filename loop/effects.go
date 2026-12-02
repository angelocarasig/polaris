package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

const (
	// effectMaxConcurrent caps effects running at once across all orders.
	effectMaxConcurrent = 5
	// effectMaxAttempts is the attempt count after which a failing effect
	// stays failed.
	effectMaxAttempts = 3
	// effectRetryBase is the delay before the first retry; each later retry
	// doubles it.
	effectRetryBase = 30 * time.Second
	// effectMaxDeferrals caps the attempts a tracker backoff may defer
	// without counting them (see effectBackoffUntil): about four days of
	// hourly rate limits, or eight hours of the Linear client's 5m outage
	// backoff.
	effectMaxDeferrals = 100
	// effectBackoffMin is the least a deferred attempt waits, for a backoff
	// whose retry time has already passed.
	effectBackoffMin = time.Second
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
	now := timeNowUTC(l.deps.Now)
	failed := reducer.EffectFailedPayload{
		EffectID: result.EffectID,
		OrderID:  effectOrderID(record.Effect),
		Type:     record.Effect.Type,
		Error:    errText,
	}
	if errors.Is(result.Err, errEffectFinal) {
		// Another attempt cannot change the outcome: fail for good now.
		l.logger.Warn("effect failed for good", "effect_id", result.EffectID, "type", string(record.Effect.Type), "error", errText)
	} else if until, ok := effectBackoffUntil(record, result.Err, now); ok {
		failed.RetryAt, failed.Deferred = until, true
		l.logger.Info("effect deferred until the tracker takes requests again",
			"effect_id", result.EffectID, "type", string(record.Effect.Type),
			"retry_at", until, "deferrals", record.Deferrals+1, "error", errText)
	} else {
		failed.RetryAt = effectRetryAt(record.Attempts, now)
		l.logger.Warn("effect failed", "effect_id", result.EffectID, "type", string(record.Effect.Type), "attempt", record.Attempts, "error", errText)
	}
	return l.emitEventChecked(ingest.EventEffectFailed, failed)
}

// effectBackoffUntil returns when to retry an effect whose attempt err
// failed because the tracker is backing off (a rate limit, or an outage the
// client waits out), and whether it did. Such an attempt is deferred to the
// tracker's own retry time and not counted against effectMaxAttempts: the
// 30s·2^n schedule would use all attempts within minutes of an hour-long
// rate limit. After effectMaxDeferrals deferrals it counts as an ordinary
// failure, so a tracker that never recovers still fails the effect.
func effectBackoffUntil(record reducer.EffectLedgerRecord, err error, now time.Time) (time.Time, bool) {
	until, ok := tracker.BackoffUntil(err)
	if !ok || record.Deferrals >= effectMaxDeferrals {
		return time.Time{}, false
	}
	return maxTime(until, now.Add(effectBackoffMin)), true
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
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
// and a lane (see effectLaneKey) run one at a time in ledger order: only the
// first unfinished effect of the lane can start, and only once its retry
// time has passed. An order's two lanes run independently, so a tracker
// effect waiting out a rate limit doesn't hold up publishing its PR.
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
		key := effectLaneKey(record.Effect)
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

// Tracker providers recorded in an order's tracker ref.
const (
	trackerProviderLocal  = "local"
	trackerProviderLinear = "linear"
)

// trackerProvider names the tracker the loop is configured with.
func trackerProvider(cfg config.Config) string {
	if cfg.Tracker.Linear.Enabled() {
		return trackerProviderLinear
	}
	return trackerProviderLocal
}

// Outcomes a tracker effect completes with, in its result payload.
const (
	// trackerOutcomeApplied means the tracker holds the requested value,
	// whether this write set it or it already did.
	trackerOutcomeApplied  = "applied"
	trackerOutcomeNotFound = "not_found"
	trackerOutcomeNoRef    = "no_tracker_ref"
	// trackerOutcomeOtherProvider means the effect was planned for a
	// tracker the loop no longer uses.
	trackerOutcomeOtherProvider = "other_provider"
)

// registerTrackerEffects registers the tracker_transition, tracker_workpad,
// tracker_link and tracker_create handlers against the loop's tracker. A tracker error only
// fails the effect, which the executor retries; it never stops the loop.
func (l *Loop) registerTrackerEffects() {
	handlers := map[reducer.EffectType]EffectHandler{
		reducer.EffectTrackerTransition: trackerTransitionHandler(l.deps.Tracker, trackerProvider(l.config)),
		reducer.EffectTrackerWorkpad:    trackerWorkpadHandler(l.deps.Tracker, trackerProvider(l.config)),
		reducer.EffectTrackerLink:       trackerLinkHandler(l.deps.Tracker, trackerProvider(l.config)),
		reducer.EffectTrackerCreate:     trackerCreateHandler(l.deps.Tracker),
	}
	for kind, handler := range handlers {
		if err := l.registerEffectHandler(kind, handler); err != nil {
			l.logger.Error("register tracker effect handler failed", "type", string(kind), "error", err)
		}
	}
}

// trackerTransitionHandler moves the issue to the payload's state. Trackers
// converge (tracker.Tracker): Transition itself does nothing when the issue
// is already there, so it never fights Linear's own GitHub automation, and
// the handler doesn't read the issue first, which cost Linear a request.
func trackerTransitionHandler(tr tracker.Tracker, provider string) EffectHandler {
	return func(ctx context.Context, effect reducer.Effect) EffectResult {
		var payload reducer.TrackerTransitionPayload
		if err := json.Unmarshal(effect.Payload, &payload); err != nil {
			return trackerEffectFailed(fmt.Errorf("decode tracker_transition payload: %w", err))
		}
		ref, skip := trackerEffectRef(payload.TrackerRef, provider)
		if skip != "" {
			return trackerEffectDone(skip)
		}
		return trackerEffectResult(tr.Transition(ctx, ref, payload.To))
	}
}

// trackerWorkpadHandler replaces the issue's workpad comment.
func trackerWorkpadHandler(tr tracker.Tracker, provider string) EffectHandler {
	return func(ctx context.Context, effect reducer.Effect) EffectResult {
		var payload reducer.TrackerWorkpadPayload
		if err := json.Unmarshal(effect.Payload, &payload); err != nil {
			return trackerEffectFailed(fmt.Errorf("decode tracker_workpad payload: %w", err))
		}
		ref, skip := trackerEffectRef(payload.TrackerRef, provider)
		if skip != "" {
			return trackerEffectDone(skip)
		}
		return trackerEffectResult(tr.UpsertWorkpad(ctx, ref, delivery.RenderWorkpad(payload.Workpad)))
	}
}

// trackerLinkHandler attaches the PR link to the issue.
func trackerLinkHandler(tr tracker.Tracker, provider string) EffectHandler {
	return func(ctx context.Context, effect reducer.Effect) EffectResult {
		var payload reducer.TrackerLinkPayload
		if err := json.Unmarshal(effect.Payload, &payload); err != nil {
			return trackerEffectFailed(fmt.Errorf("decode tracker_link payload: %w", err))
		}
		ref, skip := trackerEffectRef(payload.TrackerRef, provider)
		if skip != "" {
			return trackerEffectDone(skip)
		}
		return trackerEffectResult(tr.AttachLink(ctx, ref, payload.URL, payload.Title))
	}
}

// Outcomes a tracker_create effect completes with.
const (
	trackerOutcomeCreated = "created"
	// trackerOutcomeRejected means the tracker refused the input; retrying
	// the same input cannot help.
	trackerOutcomeRejected = "rejected"
)

// TrackerCreateResult is a tracker_create effect's result payload.
type TrackerCreateResult struct {
	Outcome string `json:"outcome"`
	Key     string `json:"key,omitempty"`
	URL     string `json:"url,omitempty"`
	Title   string `json:"title,omitempty"`
	Error   string `json:"error,omitempty"`
}

// trackerCreateHandler files the requested issue in the loop's tracker,
// whichever it is now. Trackers make a repeat of the same request ID return
// the first issue, so a retry after a crash files nothing new. A refused
// input completes the effect as rejected instead of retrying.
func trackerCreateHandler(tr tracker.Tracker) EffectHandler {
	return func(ctx context.Context, effect reducer.Effect) EffectResult {
		var payload reducer.TrackerCreatePayload
		if err := json.Unmarshal(effect.Payload, &payload); err != nil {
			return trackerEffectFailed(fmt.Errorf("decode tracker_create payload: %w", err))
		}
		issue, err := tr.Create(ctx, payload)
		var result TrackerCreateResult
		switch {
		case err == nil:
			result = TrackerCreateResult{Outcome: trackerOutcomeCreated, Key: issue.Key, URL: issue.URL, Title: issue.Title}
		case errors.Is(err, tracker.ErrInvalidCreate):
			result = TrackerCreateResult{Outcome: trackerOutcomeRejected, Error: err.Error()}
		default:
			return trackerEffectFailed(err)
		}
		data, err := json.Marshal(result)
		if err != nil {
			return trackerEffectFailed(fmt.Errorf("encode tracker_create result: %w", err))
		}
		return EffectResult{Status: reducer.EffectResultCompleted, Payload: data}
	}
}

// trackerEffectRef returns the tracker reference to write to, or the outcome
// to complete with when there is nothing to write.
func trackerEffectRef(ref state.TrackerRef, provider string) (tracker.Ref, string) {
	key := strings.TrimSpace(ref.Key)
	if key == "" {
		return tracker.Ref{}, trackerOutcomeNoRef
	}
	if ref.Provider != "" && ref.Provider != provider {
		return tracker.Ref{}, trackerOutcomeOtherProvider
	}
	return tracker.Ref{ID: strings.TrimSpace(ref.ID), Key: key}, ""
}

// trackerEffectResult maps a tracker write's error to an effect result. An
// issue the tracker no longer has completes the effect: retrying can't help.
func trackerEffectResult(err error) EffectResult {
	switch {
	case err == nil:
		return trackerEffectDone(trackerOutcomeApplied)
	case errors.Is(err, tracker.ErrNotFound):
		return trackerEffectDone(trackerOutcomeNotFound)
	default:
		return trackerEffectFailed(err)
	}
}

func trackerEffectDone(outcome string) EffectResult {
	payload, _ := json.Marshal(map[string]string{"outcome": outcome})
	return EffectResult{Status: reducer.EffectResultCompleted, Payload: payload}
}

func trackerEffectFailed(err error) EffectResult {
	return EffectResult{Status: reducer.EffectResultFailed, Err: err}
}

// Effect lanes. An order's effects run one at a time within a lane, and its
// lanes run side by side.
const (
	// effectLaneTracker holds tracker writes: transitions, the workpad and
	// links. They keep their order, so a later workpad or transition never
	// lands before an earlier one.
	effectLaneTracker = "tracker"
	// effectLaneDelivery holds everything else: pushes, PRs, rebases and
	// branch cleanup.
	effectLaneDelivery = "delivery"
)

// effectLane returns the lane an effect runs in. Nothing across lanes
// depends on completion order: an effect that needs another's result is
// planned from that effect's follow-up (tracker_transition to In Review from
// publish_pr's pr_published), and a batch's effects start in ledger order,
// so reviewReady's workpad starts before its publish.
func effectLane(kind reducer.EffectType) string {
	switch kind {
	case reducer.EffectTrackerTransition, reducer.EffectTrackerWorkpad,
		reducer.EffectTrackerLink, reducer.EffectTrackerCreate:
		return effectLaneTracker
	default:
		return effectLaneDelivery
	}
}

// effectLaneKey groups effects that must run one at a time: those of one
// order in one lane. Effects without an order_id are independent of each
// other.
func effectLaneKey(effect reducer.Effect) string {
	if orderID := effectOrderID(effect); orderID != "" {
		return "order:" + orderID + ":" + effectLane(effect.Type)
	}
	return "effect:" + effect.EffectID
}

// effectOrderID returns the order_id in an effect's payload, or "".
func effectOrderID(effect reducer.Effect) string {
	var payload struct {
		OrderID string `json:"order_id"`
	}
	if len(effect.Payload) > 0 {
		_ = json.Unmarshal(effect.Payload, &payload)
	}
	return strings.TrimSpace(payload.OrderID)
}
