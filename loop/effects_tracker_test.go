package loop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/tracker"
)

// scriptedTracker serves fixed issues and fails writes with err.
type scriptedTracker struct {
	mu     sync.Mutex
	issues []tracker.Issue
	err    error
	writes []string
	pads   []string
}

func (s *scriptedTracker) ListEligible(context.Context) ([]tracker.Issue, error) { return nil, nil }

func (s *scriptedTracker) Get(_ context.Context, keys []string) ([]tracker.Issue, error) {
	var out []tracker.Issue
	for _, issue := range s.issues {
		if slices.Contains(keys, issue.Key) {
			out = append(out, issue)
		}
	}
	return out, nil
}

func (s *scriptedTracker) record(write string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, write)
	return s.err
}

func (s *scriptedTracker) Transition(_ context.Context, ref tracker.Ref, to tracker.IssueState) error {
	return s.record("transition " + ref.ID + "/" + ref.Key + " " + string(to))
}

func (s *scriptedTracker) UpsertWorkpad(_ context.Context, ref tracker.Ref, markdown string) error {
	s.mu.Lock()
	s.pads = append(s.pads, markdown)
	s.mu.Unlock()
	return s.record("workpad " + ref.Key)
}

func (s *scriptedTracker) AttachLink(_ context.Context, ref tracker.Ref, url, title string) error {
	return s.record("link " + ref.Key + " " + url + " " + title)
}

func (s *scriptedTracker) Create(_ context.Context, in tracker.CreateInput) (tracker.Issue, error) {
	if err := s.record("create " + in.Title); err != nil {
		return tracker.Issue{}, err
	}
	return tracker.Issue{Key: "NEW-1", ID: "uuid-new-1", Title: in.Title, State: tracker.IssueTodo}, nil
}

// trackTestOrder gives order id a tracker issue with the same key, as if it
// had been created from a backlog item.
func trackTestOrder(t *testing.T, l *Loop, id string) {
	t.Helper()
	if err := l.ensureCanonicalLoaded(); err != nil {
		t.Fatalf("load canonical: %v", err)
	}
	order, ok := l.canonical.Orders[id]
	if !ok {
		t.Fatalf("order %q not in canonical state", id)
	}
	delivery := state.OrderDeliveryNode{}
	if order.Delivery != nil {
		delivery = *order.Delivery
	}
	delivery.Tracker = state.TrackerRef{Provider: trackerProviderLocal, ID: id, Key: id}
	order.Delivery = &delivery
	l.canonical.Orders[id] = order
}

// runEffectsUntilIdle runs the effect executor until a drain starts no
// effect.
func runEffectsUntilIdle(t *testing.T, l *Loop) {
	t.Helper()
	for range 20 {
		if !l.waitForEffects(5 * time.Second) {
			t.Fatal("effect handlers did not return")
		}
		if err := l.drainEffects(context.Background()); err != nil {
			t.Fatalf("drain effects: %v", err)
		}
		if len(l.effectExecutor().running) == 0 {
			return
		}
	}
	t.Fatal("effects still running after 20 rounds")
}

var handlerRef = state.TrackerRef{Provider: trackerProviderLocal, ID: "uuid-7", Key: "7"}

func trackerEffect(t *testing.T, kind reducer.EffectType, payload any) reducer.Effect {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return reducer.Effect{EffectID: "e1", Type: kind, Payload: raw}
}

func outcome(t *testing.T, result EffectResult) string {
	t.Helper()
	if result.Status != reducer.EffectResultCompleted || result.Err != nil {
		t.Fatalf("result = %+v, want completed", result)
	}
	var payload struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(result.Payload, &payload); err != nil {
		t.Fatalf("decode result payload: %v", err)
	}
	return payload.Outcome
}

func TestTrackerTransitionHandler(t *testing.T) {
	tests := []struct {
		name        string
		issues      []tracker.Issue
		ref         state.TrackerRef
		err         error
		wantOutcome string
		wantWrites  []string
		wantFailed  bool
	}{
		{
			name:        "moves the issue",
			issues:      []tracker.Issue{{Key: "7", State: tracker.IssueTodo}},
			ref:         handlerRef,
			wantOutcome: trackerOutcomeApplied,
			wantWrites:  []string{"transition uuid-7/7 in_progress"},
		},
		{
			// No read first: the tracker's Transition converges itself,
			// and a read cost Linear a request per transition.
			name:        "leaves a matching state to the converging tracker",
			issues:      []tracker.Issue{{Key: "7", State: tracker.IssueInProgress}},
			ref:         handlerRef,
			wantOutcome: trackerOutcomeApplied,
			wantWrites:  []string{"transition uuid-7/7 in_progress"},
		},
		{
			name:        "completes for an issue the tracker lost",
			ref:         handlerRef,
			err:         tracker.ErrNotFound,
			wantOutcome: trackerOutcomeNotFound,
			wantWrites:  []string{"transition uuid-7/7 in_progress"},
		},
		{
			name:       "fails on a tracker error so the executor retries",
			ref:        handlerRef,
			err:        errors.New("linear unavailable"),
			wantFailed: true,
			wantWrites: []string{"transition uuid-7/7 in_progress"},
		},
		{
			name:        "skips an issue from another tracker",
			ref:         state.TrackerRef{Provider: trackerProviderLinear, Key: "ENG-7"},
			wantOutcome: trackerOutcomeOtherProvider,
		},
		{
			name:        "skips an order with no issue",
			wantOutcome: trackerOutcomeNoRef,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := &scriptedTracker{issues: tt.issues, err: tt.err}
			handler := trackerTransitionHandler(tr, trackerProviderLocal)
			result := handler(context.Background(), trackerEffect(t, reducer.EffectTrackerTransition, reducer.TrackerTransitionPayload{
				OrderID: "7", TrackerRef: tt.ref, To: tracker.IssueInProgress,
			}))
			if tt.wantFailed {
				if result.Status != reducer.EffectResultFailed || result.Err == nil {
					t.Fatalf("result = %+v, want failed", result)
				}
			} else if got := outcome(t, result); got != tt.wantOutcome {
				t.Fatalf("outcome = %q, want %q", got, tt.wantOutcome)
			}
			if !slices.Equal(tr.writes, tt.wantWrites) {
				t.Fatalf("writes = %#v, want %#v", tr.writes, tt.wantWrites)
			}
		})
	}
}

func TestTrackerWorkpadAndLinkHandlers(t *testing.T) {
	tr := &scriptedTracker{}
	pad := delivery.Workpad{OrderID: "7", Stages: []delivery.WorkpadStage{{Name: "execute", Kind: "work", Status: "completed"}}}
	result := trackerWorkpadHandler(tr, trackerProviderLocal)(context.Background(), trackerEffect(t, reducer.EffectTrackerWorkpad,
		reducer.TrackerWorkpadPayload{OrderID: "7", TrackerRef: handlerRef, Workpad: pad}))
	if got := outcome(t, result); got != trackerOutcomeApplied {
		t.Fatalf("workpad outcome = %q", got)
	}
	if len(tr.pads) != 1 || tr.pads[0] != delivery.RenderWorkpad(pad) || !strings.HasPrefix(tr.pads[0], tracker.WorkpadMarker) {
		t.Fatalf("workpad markdown = %#v, want the rendered workpad", tr.pads)
	}

	result = trackerLinkHandler(tr, trackerProviderLocal)(context.Background(), trackerEffect(t, reducer.EffectTrackerLink,
		reducer.TrackerLinkPayload{OrderID: "7", TrackerRef: handlerRef, URL: "https://github.com/o/r/pull/3", Title: "PR #3"}))
	if got := outcome(t, result); got != trackerOutcomeApplied {
		t.Fatalf("link outcome = %q", got)
	}
	want := []string{"workpad 7", "link 7 https://github.com/o/r/pull/3 PR #3"}
	if !slices.Equal(tr.writes, want) {
		t.Fatalf("writes = %#v, want %#v", tr.writes, want)
	}
}

// TestTrackerErrorFailsEffectWithoutStoppingLoop checks that a failing
// tracker only fails the effect, which waits for its retry.
func TestTrackerErrorFailsEffectWithoutStoppingLoop(t *testing.T) {
	l, clock := newEffectTestLoop(t)
	tr := &scriptedTracker{err: errors.New("linear unavailable")}
	l.deps.Tracker = tr
	l.registerTrackerEffects()
	l.effectLedger.Record(trackerEffect(t, reducer.EffectTrackerTransition, reducer.TrackerTransitionPayload{
		OrderID: "7", TrackerRef: handlerRef, To: tracker.IssueDone,
	}))

	pumpEffects(t, l, 3)

	record := ledgerRecord(t, l, "e1")
	if record.Status != reducer.EffectLedgerPending || record.Attempts != 1 || !record.RetryAt.Equal(clock.Now().Add(effectRetryBase)) {
		t.Fatalf("record = %+v, want pending for a retry after one attempt", record)
	}
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle with a failing tracker: %v", err)
	}
}

func TestTrackerProvider(t *testing.T) {
	cfg := config.DefaultConfig()
	if got := trackerProvider(cfg); got != trackerProviderLocal {
		t.Fatalf("provider = %q, want local", got)
	}
	cfg.Tracker.Linear.Team = "ENG"
	if got := trackerProvider(cfg); got != trackerProviderLinear {
		t.Fatalf("provider = %q, want linear", got)
	}
}

func TestOrderCreatedTakesTrackerRefFromBacklog(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	l.backlog = []tracker.Issue{{Key: "12", ID: "12", URL: "file://todos.md#12", State: tracker.IssueTodo}}

	for _, id := range []string{"12", "schedule-like"} {
		if err := l.emitOrderCreated(Order{ID: id, Title: "t", Stages: []Stage{{TaskKey: "execute", Skill: "execute"}}}); err != nil {
			t.Fatalf("emit order_created %s: %v", id, err)
		}
	}
	tracked := l.canonical.Orders["12"]
	want := state.TrackerRef{Provider: trackerProviderLocal, ID: "12", Key: "12", URL: "file://todos.md#12"}
	if tracked.Delivery == nil || tracked.Delivery.Tracker != want {
		t.Fatalf("delivery = %+v, want tracker ref %+v", tracked.Delivery, want)
	}
	if other := l.canonical.Orders["schedule-like"]; other.Delivery != nil {
		t.Fatalf("untracked order delivery = %+v, want nil", other.Delivery)
	}
}

// TestCycleRecordsBacklogForTrackerRefs checks that each cycle's mise
// backlog is what order_created looks issues up in.
func TestCycleRecordsBacklogForTrackerRefs(t *testing.T) {
	backlog := []tracker.Issue{{Key: "3", Title: "x", State: tracker.IssueTodo}}
	logger, _ := newTestLogger()
	brief := mise.Brief{Backlog: backlog}
	tc := newTestLoop(t, logger, func(o *testLoopOpts) { o.brief = &brief })
	if _, _, _, _, err := tc.loop.buildCycleBrief(context.Background()); err != nil {
		t.Fatalf("build brief: %v", err)
	}
	if !slices.EqualFunc(tc.loop.backlog, backlog, func(a, b tracker.Issue) bool { return a.Key == b.Key }) {
		t.Fatalf("backlog = %#v, want %#v", tc.loop.backlog, backlog)
	}
}
