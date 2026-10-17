package metrics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// DefaultMonths is how many months a report covers when Source sets none.
const DefaultMonths = 12

// SamplesFile is where a Source keeps what each month-end commit measured,
// in its RuntimeDir beside the ratchet's baselines.
const SamplesFile = "metrics-samples.json"

// measureTimeout bounds measuring one part of one commit.
const measureTimeout = 10 * time.Minute

// MergedPRLister lists the PRs merged into the base branch since a day.
type MergedPRLister interface {
	MergedPRs(ctx context.Context, since time.Time) ([]github.MergedPR, error)
}

// Source computes reports for one project. A month-end commit's lint
// rules, ratchet counts and comments cannot change, so each is measured
// once, in the background, and kept on disk in SamplesFile: a report never
// waits for them, and serves what is measured so far.
type Source struct {
	// RepoDir is the project's repository; Ref the base branch measured.
	RepoDir string
	Ref     string
	// RuntimeDir holds canonical state (state.snapshot.json), the
	// sessions' meta.json files and SamplesFile.
	RuntimeDir string
	// CommentScript is the audit's comments.sh; empty skips comments.
	CommentScript string
	Ratchet       []config.RatchetPattern
	// GitHub lists merged PRs; nil skips them.
	GitHub MergedPRLister
	// GitHubTTL reuses the last merged-PR list for this long; zero asks
	// GitHub for every report.
	GitHubTTL time.Duration
	// Months is the window; zero means DefaultMonths.
	Months int
	Now    func() time.Time

	mu      sync.Mutex
	loaded  bool
	samples map[string]*sample
	// failed holds, by commit and part, why measuring it failed; it is
	// not tried again until the next start.
	failed  map[string]map[string]string
	queued  map[string]bool
	queue   []string
	running bool
	prs     []github.MergedPR
	prsAt   time.Time
	// stop is the worker's context, which Close cancels; closed stops new
	// workers starting, and worker is the one running.
	stop   context.Context
	cancel context.CancelFunc
	closed bool
	worker sync.WaitGroup
}

// Close stops the background worker: it cancels the measurement running,
// killing the comment check's processes, and returns once the worker has
// stopped. Reports after Close serve what was measured and start nothing.
func (s *Source) Close() {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.worker.Wait()
}

// sample is what a month-end commit measured, part by part, as kept in
// SamplesFile. A part not measured yet is unset.
type sample struct {
	Rules        []SourceCount `json:"rules,omitempty"`
	RuleWarnings []string      `json:"rule_warnings,omitempty"`
	RulesDone    bool          `json:"rules_done,omitempty"`
	Ratchets     []NamedCount  `json:"ratchets,omitempty"`
	// RatchetKey names the patterns Ratchets counted; other patterns are
	// counted again.
	RatchetKey string `json:"ratchet_key,omitempty"`
	Comments   *int   `json:"comments,omitempty"`
}

// The parts of a sample, as failures name them.
const (
	partRules    = "lint rules"
	partRatchets = "ratchet counts"
	partComments = "comments"
)

// Report measures the window ending this month. What cannot be measured is
// a warning in the report; only a base branch that cannot be read fails it.
// Month-end commits not measured yet are counted in Measuring and measured
// in the background.
func (s *Source) Report(ctx context.Context) (Report, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	n := s.Months
	if n <= 0 {
		n = DefaultMonths
	}
	months := Months(now, n)
	report := Report{GeneratedAt: now.UTC(), Ref: s.Ref, Months: months, Warnings: []string{},
		LintRules: []RuleSample{}, Comments: []CountSample{}, Ratchets: []RatchetSample{}}
	warn := func(source string, err error) {
		report.Warnings = append(report.Warnings, source+": "+err.Error())
	}

	head, err := gitOut(ctx, s.RepoDir, "rev-parse", "--verify", "--end-of-options", s.Ref+"^{commit}")
	if err != nil {
		return Report{}, fmt.Errorf("read the base branch %s: %w", s.Ref, err)
	}
	report.Head = strings.TrimSpace(head)
	if report.Reverts, err = Reverts(ctx, s.RepoDir, s.Ref, months); err != nil {
		return Report{}, err
	}
	ends, err := MonthEnds(ctx, s.RepoDir, s.Ref, months)
	if err != nil {
		return Report{}, err
	}
	if s.CommentScript == "" {
		warn("comment check", errors.New("the audit skill's comments.sh was not found"))
	}
	s.collect(ends, &report)

	prs, err := s.mergedPRs(ctx, monthStart(months[0]), now)
	switch {
	case err != nil:
		warn("GitHub", err)
	default:
		report.MergedPRs = MergedPerMonth(prs, months)
		if len(prs) >= github.MergedPRLimit {
			warn("GitHub", fmt.Errorf("answered with %d merged PRs, the most one call reads, so the oldest months may be short", len(prs)))
		}
	}

	canonical, err := s.canonicalState()
	if err != nil {
		warn("Polaris state", err)
	}
	costs, err := ReadSessionCosts(s.RuntimeDir)
	if err != nil {
		warn("session costs", err)
	}
	report.Tickets = Tickets(canonical, costs, months)
	return report, nil
}

// collect adds each month-end commit's measured parts to report, with the
// warnings they left, counts the commits still to measure, and queues them
// for the background worker.
func (s *Source) collect(ends []MonthSHA, report *Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	key := ratchetKey(s.Ratchet)
	for _, end := range ends {
		got := s.samples[end.SHA]
		if got == nil {
			got = &sample{}
		}
		if got.RulesDone {
			report.LintRules = append(report.LintRules, RuleSample{Month: end.Month, SHA: end.SHA, Sources: got.Rules})
			for _, w := range got.RuleWarnings {
				report.Warnings = append(report.Warnings, "lint rules: "+w)
			}
		}
		if got.RatchetKey == key {
			report.Ratchets = append(report.Ratchets, RatchetSample{Month: end.Month, SHA: end.SHA, Counts: got.Ratchets})
		}
		if got.Comments != nil && s.CommentScript != "" {
			report.Comments = append(report.Comments, CountSample{Month: end.Month, SHA: end.SHA, Count: *got.Comments})
		}
		for _, part := range []string{partRules, partRatchets, partComments} {
			if why, ok := s.failed[end.SHA][part]; ok {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s at %s: %s", part, short(end.SHA), why))
			}
		}
		if len(s.missing(end.SHA, key)) > 0 {
			report.Measuring++
			if !s.queued[end.SHA] {
				s.queued[end.SHA] = true
				s.queue = append(s.queue, end.SHA)
			}
		}
	}
	if len(s.queue) > 0 && !s.running && !s.closed {
		if s.stop == nil {
			s.stop, s.cancel = context.WithCancel(context.Background())
		}
		s.running = true
		s.worker.Add(1)
		go s.work(s.stop)
	}
}

// missing lists the parts of sha neither measured nor failed. Callers
// hold s.mu.
func (s *Source) missing(sha, key string) []string {
	got := s.samples[sha]
	if got == nil {
		got = &sample{}
	}
	var parts []string
	if !got.RulesDone {
		parts = append(parts, partRules)
	}
	if got.RatchetKey != key {
		parts = append(parts, partRatchets)
	}
	if got.Comments == nil && s.CommentScript != "" {
		parts = append(parts, partComments)
	}
	var left []string
	for _, part := range parts {
		if _, failed := s.failed[sha][part]; !failed {
			left = append(left, part)
		}
	}
	return left
}

// work measures queued commits one by one, the fast parts first, without
// holding s.mu while git or the comment check runs, and keeps each part as
// it is measured. It stops when stop ends; a part cut short then is not a
// failure, and is measured after the next start.
func (s *Source) work(stop context.Context) {
	defer s.worker.Done()
	for {
		s.mu.Lock()
		if len(s.queue) == 0 || stop.Err() != nil {
			s.running = false
			s.mu.Unlock()
			return
		}
		sha := s.queue[0]
		s.queue = s.queue[1:]
		delete(s.queued, sha)
		key := ratchetKey(s.Ratchet)
		parts := s.missing(sha, key)
		s.mu.Unlock()

		for _, part := range parts {
			ctx, cancel := context.WithTimeout(stop, measureTimeout)
			update, err := s.measure(ctx, sha, part, key)
			cancel()
			if stop.Err() != nil {
				break
			}
			s.mu.Lock()
			if err != nil {
				if s.failed[sha] == nil {
					s.failed[sha] = map[string]string{}
				}
				s.failed[sha][part] = err.Error()
			} else {
				got := s.samples[sha]
				if got == nil {
					got = &sample{}
					s.samples[sha] = got
				}
				update(got)
				s.save()
			}
			s.mu.Unlock()
		}
	}
}

// measure measures one part of commit sha, returning how to record it.
func (s *Source) measure(ctx context.Context, sha, part, key string) (func(*sample), error) {
	switch part {
	case partRules:
		rules, warnings, err := LintRules(ctx, s.RepoDir, sha)
		if err != nil {
			return nil, err
		}
		return func(got *sample) { got.Rules, got.RuleWarnings, got.RulesDone = rules, warnings, true }, nil
	case partRatchets:
		counts, err := Ratchets(ctx, s.RepoDir, sha, s.Ratchet)
		if err != nil {
			return nil, err
		}
		return func(got *sample) { got.Ratchets, got.RatchetKey = counts, key }, nil
	default:
		count, err := Comments(ctx, s.RepoDir, sha, s.CommentScript)
		if err != nil {
			return nil, err
		}
		return func(got *sample) { got.Comments = &count }, nil
	}
}

// load reads SamplesFile the first time; one that cannot be read starts
// empty and is measured again. Callers hold s.mu.
func (s *Source) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.samples = map[string]*sample{}
	s.failed = map[string]map[string]string{}
	s.queued = map[string]bool{}
	data, err := os.ReadFile(filepath.Join(s.RuntimeDir, SamplesFile))
	if err != nil {
		return
	}
	var kept map[string]*sample
	if json.Unmarshal(data, &kept) == nil {
		for sha, got := range kept {
			if got != nil {
				s.samples[sha] = got
			}
		}
	}
}

// save writes the samples to SamplesFile. Failing to costs only measuring
// again after a restart. Callers hold s.mu.
func (s *Source) save() {
	data, err := json.MarshalIndent(s.samples, "", "  ")
	if err != nil {
		return
	}
	_ = filex.WriteFileAtomic(filepath.Join(s.RuntimeDir, SamplesFile), append(data, '\n'))
}

// ratchetKey names a set of ratchet patterns, so counts of other patterns
// are not reused.
func ratchetKey(patterns []config.RatchetPattern) string {
	data, _ := json.Marshal(patterns)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// mergedPRs asks GitHub for the PRs merged since, or reuses the last answer
// within GitHubTTL. s.mu is not held while GitHub answers.
func (s *Source) mergedPRs(ctx context.Context, since, now time.Time) ([]github.MergedPR, error) {
	if s.GitHub == nil {
		return nil, errors.New("not configured: set [github] to count merged PRs")
	}
	s.mu.Lock()
	if s.GitHubTTL > 0 && !s.prsAt.IsZero() && now.Sub(s.prsAt) < s.GitHubTTL {
		prs := s.prs
		s.mu.Unlock()
		return prs, nil
	}
	s.mu.Unlock()
	prs, err := s.GitHub.MergedPRs(ctx, since)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.prs, s.prsAt = prs, now
	s.mu.Unlock()
	return prs, nil
}

// canonicalState reads the loop's durable state; none yet is no orders.
func (s *Source) canonicalState() (state.State, error) {
	snapshot, err := reducer.ReadSnapshot(filepath.Join(s.RuntimeDir, "state.snapshot.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return state.State{}, nil
	}
	if err != nil {
		return state.State{}, err
	}
	return snapshot.State, nil
}

// MergedPerMonth counts prs by the month they merged in, for months.
func MergedPerMonth(prs []github.MergedPR, months []string) []MonthValue {
	counts := map[string]int{}
	for _, pr := range prs {
		counts[pr.MergedAt.UTC().Format(monthLayout)]++
	}
	out := make([]MonthValue, 0, len(months))
	for _, m := range months {
		out = append(out, MonthValue{Month: m, Value: counts[m]})
	}
	return out
}
