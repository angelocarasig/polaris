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
	"github.com/angelocarasig/polaris/internal/reducer"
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

// externalPoll is one poll's result.
type externalPoll struct {
	Observations []ExternalObservation
	// MainHead is the base branch's head on the remote, or "" when the
	// poll did not read it.
	MainHead string
}

func (p externalPoll) empty() bool {
	return len(p.Observations) == 0 && p.MainHead == ""
}

// externalSyncer polls the tracker and GitHub for the loop's delivery
// orders, and the remote for the base branch's head, and hands what it
// read to the main goroutine over a channel. It never changes canonical
// state.
type externalSyncer struct {
	tracker  tracker.Tracker
	github   GitHub // nil until delivery is wired
	base     string // the branch PRs target, read for main_advanced
	interval time.Duration
	now      func() time.Time
	logger   *slog.Logger

	targets atomic.Pointer[[]externalTarget]
	// watchMain is set while some order follows main, so its head is
	// worth reading.
	watchMain    atomic.Bool
	observations chan externalPoll

	// Owned by whichever goroutine is polling: the startup poll on the
	// main goroutine, then the background goroutine.
	trackerRetryAt time.Time
	budget         requestBudget
	// appliedMainHead is the base branch head the main goroutine last
	// applied, so an unchanged head is not sent again. It is set only after
	// the apply succeeds, so a failed one is sent again on the next poll.
	appliedMainHead atomic.Pointer[string]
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
		base:         cfg.GitHub.Base,
		interval:     interval,
		now:          now,
		logger:       logger,
		observations: make(chan externalPoll, 1),
		budget:       requestBudget{limit: githubPollBudget, window: githubBudgetWindow},
	}
}

// setTargets replaces the orders the next poll reads, and whether it reads
// the base branch's head.
func (s *externalSyncer) setTargets(targets []externalTarget, watchMain bool) {
	s.targets.Store(&targets)
	s.watchMain.Store(watchMain)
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
			result := s.poll(ctx, s.currentTargets())
			if result.empty() {
				continue
			}
			select {
			case s.observations <- result:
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
// in review and its issue asks for rework. While some order follows main,
// the base branch's head is read last, so it is at least as new as any
// merge the poll saw. A read that fails is left out and retried on the
// next poll.
func (s *externalSyncer) poll(ctx context.Context, targets []externalTarget) externalPoll {
	watchMain := s.watchMain.Load()
	if len(targets) == 0 && !watchMain {
		return externalPoll{}
	}
	ctx, cancel := context.WithTimeout(ctx, externalPollTimeout)
	defer cancel()
	result := externalPoll{Observations: s.readTargets(ctx, targets)}
	if watchMain {
		result.MainHead = s.readMainHead(ctx)
	}
	return result
}

// readMainHead returns the base branch's head on the remote when it differs
// from the last one applied, or "" when it is unchanged or can't be read.
// ls-remote is a git call, not a GitHub API request, so it costs nothing
// from the budget.
func (s *externalSyncer) readMainHead(ctx context.Context) string {
	if s.github == nil {
		return ""
	}
	head, err := s.github.RemoteHead(ctx, s.base)
	if err != nil {
		s.logger.Warn("external poll: base branch head read failed", "base", s.base, "error", err)
		return ""
	}
	head = strings.TrimSpace(head)
	if applied := s.appliedMainHead.Load(); applied != nil && *applied == head {
		return ""
	}
	return head
}

// mainHeadApplied records head as applied by the main goroutine.
func (s *externalSyncer) mainHeadApplied(head string) {
	s.appliedMainHead.Store(&head)
}

// readTargets reads every target's issue and PR once.
func (s *externalSyncer) readTargets(ctx context.Context, targets []externalTarget) []ExternalObservation {
	if len(targets) == 0 {
		return nil
	}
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
	l.external.setTargets(externalTargets(l.canonical, trackerProvider(l.config)), watchesMain(l.canonical))
}

// watchesMain reports whether any order is rebased when main moves.
func watchesMain(current state.State) bool {
	for _, order := range current.Orders {
		if reducer.FollowsMain(order) {
			return true
		}
	}
	return false
}

// syncExternalNow polls once on the main goroutine and applies the result.
// The loop runs it at startup, so anything that changed while Polaris was
// stopped applies before the first dispatch.
func (l *Loop) syncExternalNow(ctx context.Context) error {
	if l.external == nil {
		return nil
	}
	l.publishExternalTargets()
	return l.applyExternalPoll(l.external.poll(ctx, l.external.currentTargets()))
}

// drainExternalObservations applies the poller's waiting observations.
func (l *Loop) drainExternalObservations() error {
	if l.external == nil {
		return nil
	}
	for {
		select {
		case result := <-l.external.observations:
			if err := l.applyExternalPoll(result); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// applyExternalPoll turns a poll's observations into reducer events against
// current canonical state. A PR merged or closed, or an issue cancelled,
// mid-cook also stops the order's live session. Then, if main has a new
// head, it emits main_advanced: the head the poll read, or else the merge
// commit of a PR whose merge it just applied. Only a failure to persist
// canonical state is returned.
func (l *Loop) applyExternalPoll(result externalPoll) error {
	if result.empty() {
		return nil
	}
	if err := l.ensureCanonicalLoaded(); err != nil {
		return err
	}
	changed := false
	mainHead := result.MainHead
	for _, obs := range result.Observations {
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
			switch ev.Type {
			case ingest.EventPRClosed, ingest.EventIssueCancelledExternal:
				l.stopOrderCook(obs.OrderID, "order cancelled outside Polaris, stopping cook")
			case ingest.EventIssueDoneExternal:
				l.stopOrderCook(obs.OrderID, "issue done outside Polaris, stopping the order's sessions")
			case ingest.EventPRMerged:
				// The order's land session may still be running. Its work is
				// done once the PR merged, and delete_branch is about to
				// remove the worktree under it, so stop it first.
				l.stopOrderCook(obs.OrderID, "PR merged, stopping the order's session")
				merged, ok := ev.Payload.(reducer.PRMergedPayload)
				if !ok {
					break
				}
				if head := strings.TrimSpace(merged.HeadSHA); head != "" && order.Delivery != nil && head != order.Delivery.HeadSHA {
					l.logger.Warn("PR merged at a head Polaris did not prove",
						"order_id", obs.OrderID, "pr", merged.PRNumber, "merged_head", head, "proved_head", order.Delivery.HeadSHA)
				}
				l.recordLandBaseline(order, merged)
				if mainHead == "" {
					mainHead = strings.TrimSpace(merged.MergeSHA)
				}
			}
		}
	}
	if mainHead != "" && mainHead != l.canonical.MainHeadSHA {
		applied, err := l.emitOrderEventApplied(ingest.EventMainAdvanced, reducer.MainAdvancedPayload{
			NewBaseSHA:     mainHead,
			ReplanOrderIDs: l.lostRebases(),
		})
		if err != nil {
			return err
		}
		if applied {
			changed = true
			l.logger.Info("main advanced", "head", mainHead)
		}
	}
	// The head the poll read is in canonical state now, or already was.
	if result.MainHead != "" && l.external != nil {
		l.external.mainHeadApplied(result.MainHead)
	}
	if !changed {
		return nil
	}
	return l.writeProjectionState()
}
