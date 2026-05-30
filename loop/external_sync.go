package loop

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

const (
	// externalPollTimeout bounds one poll's tracker and GitHub calls.
	externalPollTimeout = time.Minute
	// githubPollBudget is how many GitHub requests the poller makes per
	// githubBudgetWindow. GitHub allows 5,000 per hour per user; the rest
	// is left for effect handlers and agents using the same account.
	githubPollBudget   = 4000
	githubBudgetWindow = time.Hour
	// externalStopTimeout is how long shutdown waits for a poll in flight.
	externalStopTimeout = 5 * time.Second
)

// externalTarget is what the poller reads for one order. The main
// goroutine snapshots it from canonical state; the poller never reads
// canonical state itself.
type externalTarget struct {
	OrderID string
	// TrackerKey is the order's issue key on the configured tracker, or
	// empty when it has none there.
	TrackerKey string
	// PRNumber is the order's PR, or 0 before one is opened.
	PRNumber int
	// InReview is set while the order is in review, when a Rework entered
	// after ReviewRequestedAt needs the PR's line comments as feedback.
	InReview          bool
	ReviewRequestedAt time.Time
}

// wantsLineComments reports whether issue asks the target for rework in its
// current review round, so the rework's feedback must include line comments.
func (t externalTarget) wantsLineComments(issue *tracker.Issue) bool {
	return t.InReview && issue != nil && issue.State == tracker.IssueRework &&
		issue.StateChangedAt.After(t.ReviewRequestedAt)
}

// externalSyncer polls the tracker and GitHub for the loop's delivery
// orders and hands observations to the main goroutine over a channel. It
// never changes canonical state.
type externalSyncer struct {
	tracker  tracker.Tracker
	github   GitHub // nil until delivery is wired
	interval time.Duration
	now      func() time.Time
	logger   *slog.Logger

	targets      atomic.Pointer[[]externalTarget]
	observations chan []ExternalObservation

	// Owned by whichever goroutine is polling: the startup poll on the
	// main goroutine, then the background goroutine.
	trackerRetryAt time.Time
	budget         requestBudget
	// nextStart is the index in the sorted targets where the next poll
	// starts reading.
	nextStart int

	stopOnce sync.Once
	done     chan struct{}
}

func newExternalSyncer(tr tracker.Tracker, gh GitHub, cfg config.Config, now func() time.Time, logger *slog.Logger) *externalSyncer {
	interval := cfg.Polling.Interval
	if interval <= 0 {
		interval = config.DefaultPollingInterval
	}
	return &externalSyncer{
		tracker:      tr,
		github:       gh,
		interval:     interval,
		now:          now,
		logger:       logger,
		observations: make(chan []ExternalObservation, 1),
		budget:       requestBudget{limit: githubPollBudget, window: githubBudgetWindow},
	}
}

// setTargets replaces the orders the next poll reads.
func (s *externalSyncer) setTargets(targets []externalTarget) {
	s.targets.Store(&targets)
}

func (s *externalSyncer) currentTargets() []externalTarget {
	if p := s.targets.Load(); p != nil {
		return *p
	}
	return nil
}

// start polls every interval until ctx ends, sending each poll's
// observations to the main goroutine and waking it through wake.
func (s *externalSyncer) start(ctx context.Context, wake chan<- struct{}) {
	if s == nil {
		return
	}
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			observations := s.poll(ctx, s.currentTargets())
			if len(observations) == 0 {
				continue
			}
			select {
			case s.observations <- observations:
				enqueueRuntimeCycle(wake)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// wait waits up to timeout for the polling goroutine to return after its
// context ended.
func (s *externalSyncer) wait(timeout time.Duration) {
	if s == nil || s.done == nil {
		return
	}
	s.stopOnce.Do(func() {
		select {
		case <-s.done:
		case <-time.After(timeout):
			s.logger.Warn("external poller did not stop before the shutdown deadline", "timeout", timeout)
		}
	})
}

// poll reads every target's issue and PR once. Issues come from one
// tracker call, skipped while the tracker's rate limit is in force; each
// PR costs one GitHub call, plus one for line comments when the order is
// in review and its issue asks for rework. A read that fails is left out
// and retried on the next poll.
func (s *externalSyncer) poll(ctx context.Context, targets []externalTarget) []ExternalObservation {
	if len(targets) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, externalPollTimeout)
	defer cancel()
	now := s.now()
	issues := s.readIssues(ctx, targets, now)

	// Each poll starts one target further along, so when the GitHub budget
	// runs out mid-poll it is not always the same orders that go unread.
	start := s.nextStart % len(targets)
	s.nextStart = start + 1

	observations := make([]ExternalObservation, 0, len(targets))
	for i := range targets {
		target := targets[(start+i)%len(targets)]
		obs := ExternalObservation{OrderID: target.OrderID, ObservedAt: now}
		if issue, ok := issues[target.TrackerKey]; ok && target.TrackerKey != "" {
			obs.Issue = &issue
		}
		s.readPR(ctx, target, &obs, now)
		if obs.Issue != nil || obs.PR != nil {
			observations = append(observations, obs)
		}
	}
	return observations
}

// readIssues returns the targets' tracker issues by key.
func (s *externalSyncer) readIssues(ctx context.Context, targets []externalTarget, now time.Time) map[string]tracker.Issue {
	var keys []string
	for _, target := range targets {
		if target.TrackerKey != "" && !slices.Contains(keys, target.TrackerKey) {
			keys = append(keys, target.TrackerKey)
		}
	}
	if len(keys) == 0 || s.tracker == nil || now.Before(s.trackerRetryAt) {
		return nil
	}
	got, err := s.tracker.Get(ctx, keys)
	if err != nil {
		var limited tracker.ErrRateLimited
		if errors.As(err, &limited) {
			s.trackerRetryAt = limited.RetryAt
			if s.trackerRetryAt.IsZero() {
				s.trackerRetryAt = now.Add(s.interval)
			}
		}
		s.logger.Warn("external poll: tracker read failed", "issues", len(keys), "error", err)
		return nil
	}
	issues := make(map[string]tracker.Issue, len(got))
	for _, issue := range got {
		issues[issue.Key] = issue
	}
	return issues
}

// readPR fills obs with the target's PR and its feedback. A rework needs
// all of the PR's feedback: without it revise would be briefed on part of
// the comments, or told nobody commented. So when the issue asks for a
// current rework and any PR read is skipped or fails, the issue is left
// out of obs until a later poll can read everything.
func (s *externalSyncer) readPR(ctx context.Context, target externalTarget, obs *ExternalObservation, now time.Time) {
	needsFeedback := target.wantsLineComments(obs.Issue)
	if target.PRNumber <= 0 || s.github == nil {
		return
	}
	if !s.budget.take(now) {
		if needsFeedback {
			obs.Issue = nil
		}
		return
	}
	pr, err := s.github.ViewPR(ctx, target.PRNumber)
	if err != nil {
		s.logger.Warn("external poll: PR read failed", "order_id", target.OrderID, "pr_number", target.PRNumber, "error", err)
		if needsFeedback {
			obs.Issue = nil
		}
		return
	}
	obs.PR = &pr
	if !needsFeedback {
		obs.Feedback = prFeedback(pr, nil)
		return
	}
	if !s.budget.take(now) {
		obs.Issue = nil
		return
	}
	lines, err := s.github.LineComments(ctx, target.PRNumber)
	if err != nil {
		s.logger.Warn("external poll: PR line comments read failed", "order_id", target.OrderID, "pr_number", target.PRNumber, "error", err)
		obs.Issue = nil
		return
	}
	obs.Feedback = prFeedback(pr, lines)
}

// requestBudget allows at most limit requests per window.
type requestBudget struct {
	limit       int
	window      time.Duration
	windowStart time.Time
	used        int
}

// take spends one request, reporting false when the window's budget is
// spent.
func (b *requestBudget) take(now time.Time) bool {
	if b.windowStart.IsZero() || now.Sub(b.windowStart) >= b.window {
		b.windowStart = now
		b.used = 0
	}
	if b.used >= b.limit {
		return false
	}
	b.used++
	return true
}

// externalTargets returns the non-terminal delivery orders that have a
// tracker issue on the configured tracker or a PR.
func externalTargets(current state.State, provider string) []externalTarget {
	targets := make([]externalTarget, 0)
	for _, order := range current.Orders {
		delivery := order.Delivery
		if delivery == nil || order.Status.IsTerminal() {
			continue
		}
		target := externalTarget{
			OrderID:  order.OrderID,
			PRNumber: delivery.PRNumber,
		}
		if order.Status == state.OrderInReview {
			target.InReview = true
			target.ReviewRequestedAt = delivery.ReviewRequestedAt
		}
		if ref := delivery.Tracker; ref.Key != "" && (ref.Provider == "" || ref.Provider == provider) {
			target.TrackerKey = ref.Key
		}
		if target.TrackerKey == "" && target.PRNumber <= 0 {
			continue
		}
		targets = append(targets, target)
	}
	slices.SortFunc(targets, func(a, b externalTarget) int { return strings.Compare(a.OrderID, b.OrderID) })
	return targets
}

// publishExternalTargets hands the poller the orders to read next.
func (l *Loop) publishExternalTargets() {
	if l.external == nil {
		return
	}
	l.external.setTargets(externalTargets(l.canonical, trackerProvider(l.config)))
}

// syncExternalNow polls once on the main goroutine and applies the result.
// The loop runs it at startup, so anything that changed while Polaris was
// stopped applies before the first dispatch.
func (l *Loop) syncExternalNow(ctx context.Context) error {
	if l.external == nil {
		return nil
	}
	l.publishExternalTargets()
	return l.applyExternalObservations(l.external.poll(ctx, l.external.currentTargets()))
}

// drainExternalObservations applies the poller's waiting observations.
func (l *Loop) drainExternalObservations() error {
	if l.external == nil {
		return nil
	}
	for {
		select {
		case observations := <-l.external.observations:
			if err := l.applyExternalObservations(observations); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// applyExternalObservations turns observations into reducer events against
// current canonical state. A PR closed or an issue cancelled mid-cook also
// stops the order's live session. Only a failure to persist canonical
// state is returned.
func (l *Loop) applyExternalObservations(observations []ExternalObservation) error {
	if len(observations) == 0 {
		return nil
	}
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	changed := false
	for _, obs := range observations {
		order, ok := l.canonical.Orders[obs.OrderID]
		if !ok {
			continue
		}
		for _, ev := range externalEvents(order, obs, l.canonical.Mode) {
			applied, err := l.emitOrderEventApplied(ev.Type, ev.Payload)
			if err != nil {
				return err
			}
			if !applied {
				continue
			}
			changed = true
			l.logger.Info("external change applied", "order_id", obs.OrderID, "event", string(ev.Type))
			if ev.Type == ingest.EventPRClosed || ev.Type == ingest.EventIssueCancelledExternal {
				l.stopOrderCook(obs.OrderID, "order cancelled outside Polaris, stopping cook")
			}
		}
	}
	if !changed {
		return nil
	}
	return l.writeProjectionState()
}
