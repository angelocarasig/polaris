package metrics

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// DefaultMonths is how many months a report covers when Source sets none.
const DefaultMonths = 12

// MergedPRLister lists the PRs merged into the base branch since a day.
type MergedPRLister interface {
	MergedPRs(ctx context.Context, since time.Time) ([]github.MergedPR, error)
}

// Source computes reports for one project. A month-end commit is measured
// once: its lint rules, comments and ratchet counts cannot change, so they
// are kept in memory by SHA.
type Source struct {
	// RepoDir is the project's repository; Ref the base branch measured.
	RepoDir string
	Ref     string
	// RuntimeDir holds canonical state (state.snapshot.json) and the
	// sessions' meta.json files.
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
	samples map[string]sample
	prs     []github.MergedPR
	prsAt   time.Time
}

// sample is what a month-end commit measured.
type sample struct {
	rules    []SourceCount
	ratchets []NamedCount
	comments int
}

// Report measures the window ending this month. What cannot be measured is
// a warning in the report; only a base branch that cannot be read fails it.
func (s *Source) Report(ctx context.Context) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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

	head, err := gitOut(ctx, s.RepoDir, "rev-parse", "--verify", s.Ref+"^{commit}")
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
	for _, end := range ends {
		got, err := s.measure(ctx, end.SHA)
		if err != nil {
			warn("commit "+short(end.SHA), err)
			continue
		}
		report.LintRules = append(report.LintRules, RuleSample{Month: end.Month, SHA: end.SHA, Sources: got.rules})
		report.Ratchets = append(report.Ratchets, RatchetSample{Month: end.Month, SHA: end.SHA, Counts: got.ratchets})
		if s.CommentScript != "" {
			report.Comments = append(report.Comments, CountSample{Month: end.Month, SHA: end.SHA, Count: got.comments})
		}
	}

	prs, err := s.mergedPRs(ctx, monthStart(months[0]), now)
	if err != nil {
		warn("GitHub", err)
	} else {
		report.MergedPRs = MergedPerMonth(prs, months)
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

// measure returns what commit sha measured, measuring it the first time.
func (s *Source) measure(ctx context.Context, sha string) (sample, error) {
	if got, ok := s.samples[sha]; ok {
		return got, nil
	}
	rules, err := LintRules(ctx, s.RepoDir, sha)
	if err != nil {
		return sample{}, err
	}
	ratchets, err := Ratchets(ctx, s.RepoDir, sha, s.Ratchet)
	if err != nil {
		return sample{}, err
	}
	got := sample{rules: rules, ratchets: ratchets}
	if s.CommentScript != "" {
		if got.comments, err = Comments(ctx, s.RepoDir, sha, s.CommentScript); err != nil {
			return sample{}, err
		}
	}
	if s.samples == nil {
		s.samples = map[string]sample{}
	}
	s.samples[sha] = got
	return got, nil
}

// mergedPRs asks GitHub for the PRs merged since, or reuses the last answer
// within GitHubTTL.
func (s *Source) mergedPRs(ctx context.Context, since, now time.Time) ([]github.MergedPR, error) {
	if s.GitHub == nil {
		return nil, errors.New("not configured: set [github] to count merged PRs")
	}
	if s.GitHubTTL > 0 && !s.prsAt.IsZero() && now.Sub(s.prsAt) < s.GitHubTTL {
		return s.prs, nil
	}
	prs, err := s.GitHub.MergedPRs(ctx, since)
	if err != nil {
		return nil, err
	}
	s.prs, s.prsAt = prs, now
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
