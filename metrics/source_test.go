package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/reducer"
)

type fakePRs struct {
	prs   []github.MergedPR
	err   error
	since []time.Time
}

func (f *fakePRs) MergedPRs(_ context.Context, since time.Time) ([]github.MergedPR, error) {
	f.since = append(f.since, since)
	return f.prs, f.err
}

func TestMergedPerMonth(t *testing.T) {
	prs := []github.MergedPR{
		{Number: 1, MergedAt: at("2026-10-01T00:00:00Z")},
		{Number: 2, MergedAt: at("2026-10-31T23:59:59Z")},
		{Number: 3, MergedAt: at("2026-11-15T12:00:00Z")},
		{Number: 4, MergedAt: at("2026-08-15T12:00:00Z")},
	}
	got := MergedPerMonth(prs, []string{"2026-09", "2026-10", "2026-11"})
	want := []MonthValue{{Month: "2026-09", Value: 0}, {Month: "2026-10", Value: 2}, {Month: "2026-11", Value: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged = %+v, want %+v", got, want)
	}
}

// countingScript wraps the comment check so a test can count its runs.
func countingScript(t *testing.T) (script, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "runs.log")
	script = filepath.Join(dir, "comments.sh")
	body := "#!/bin/sh\necho run >> '" + log + "'\nexec sh '" + commentScript(t) + "' \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, log
}

func runs(t *testing.T, log string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run\n")
}

// TestSourceReport builds the whole report from a fixture repository,
// canonical state and session costs, and GitHub. A GitHub failure is a
// warning, not a failed report; each month-end commit is measured once.
func TestSourceReport(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-10-05T10:00:00Z", map[string]string{"main.go": "package main\n// one\n", ".swift-format": `{"rules": {"A": true}}`}, "feat: a")
	oct := r.commit("2026-10-20T10:00:00Z", map[string]string{"App/A.swift": "q.asyncAfter(deadline: .now()) {}\n"}, "feat: b")
	nov := r.commit("2026-11-03T10:00:00Z", map[string]string{"main.go": "package main\n"}, "fix: drop the comment")

	runtime := t.TempDir()
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtime, "state.snapshot.json"), reducer.BuildSnapshot(ticketState(), nil, time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runtime, "sessions", "s-b-drive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "sessions", "s-b-drive", "meta.json"), []byte(`{"total_cost_usd":1.5}`), 0o644); err != nil {
		t.Fatal(err)
	}

	script, log := countingScript(t)
	prs := &fakePRs{prs: []github.MergedPR{{Number: 41, MergedAt: at("2026-11-28T10:00:00Z")}}}
	src := &Source{
		RepoDir: r.dir, Ref: "main", RuntimeDir: runtime, CommentScript: script,
		Ratchet: config.DefaultRatchetPatterns(), GitHub: prs, Months: 2,
		Now: func() time.Time { return at("2026-11-30T12:00:00Z") },
	}
	report, err := src.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Head != nov || !reflect.DeepEqual(report.Months, []string{"2026-10", "2026-11"}) {
		t.Fatalf("head %s months %v", report.Head, report.Months)
	}
	if !reflect.DeepEqual(report.MergedPRs, []MonthValue{{Month: "2026-10", Value: 0}, {Month: "2026-11", Value: 1}}) {
		t.Fatalf("merged = %+v", report.MergedPRs)
	}
	if len(prs.since) != 1 || !prs.since[0].Equal(at("2026-10-01T00:00:00Z")) {
		t.Fatalf("GitHub asked since %v, want the window's first day", prs.since)
	}
	if want := []CountSample{{Month: "2026-10", SHA: oct, Count: 1}, {Month: "2026-11", SHA: nov, Count: 0}}; !reflect.DeepEqual(report.Comments, want) {
		t.Fatalf("comments = %+v\nwant %+v", report.Comments, want)
	}
	if got := report.Ratchets[0]; got.Month != "2026-10" || got.Counts[0] != (NamedCount{Name: "asyncAfter", Count: 1}) {
		t.Fatalf("ratchets = %+v", report.Ratchets)
	}
	if got := report.LintRules[1]; got.Month != "2026-11" || !reflect.DeepEqual(got.Sources, []SourceCount{{Source: "swift-format", Count: 1}}) {
		t.Fatalf("lint rules = %+v", report.LintRules)
	}
	if report.Tickets.Cost.Tickets != 2 || report.Tickets.Outcomes[0].Count != 2 {
		t.Fatalf("tickets = %+v", report.Tickets)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("warnings = %v", report.Warnings)
	}
	if n := runs(t, log); n != 2 {
		t.Fatalf("comment check ran %d times, want once per month-end commit", n)
	}

	// Asked again: the month-end commits are measured already, and a
	// GitHub that fails now leaves a warning and an empty series.
	prs.err = errors.New("gh: HTTP 401")
	report, err = src.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n := runs(t, log); n != 2 {
		t.Fatalf("comment check ran %d times after a second report, want 2", n)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "GitHub") || !strings.Contains(report.Warnings[0], "HTTP 401") {
		t.Fatalf("warnings = %v, want the GitHub failure", report.Warnings)
	}
	if report.MergedPRs != nil {
		t.Fatalf("merged = %+v, want none when GitHub failed", report.MergedPRs)
	}
	if _, err := json.Marshal(report); err != nil {
		t.Fatal(err)
	}
}

// TestSourceReportWithoutGitHubOrScript reports what it can: no GitHub and
// no comment check each leave a warning.
func TestSourceReportWithoutGitHubOrScript(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-11-03T10:00:00Z", nil, "feat: a")
	src := &Source{RepoDir: r.dir, Ref: "main", RuntimeDir: t.TempDir(), Months: 1, Now: func() time.Time { return at("2026-11-30T12:00:00Z") }}
	report, err := src.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Warnings, "\n")
	if !strings.Contains(joined, "GitHub") || !strings.Contains(joined, "comment check") {
		t.Fatalf("warnings = %v, want GitHub and the comment check named", report.Warnings)
	}
	if len(report.Comments) != 0 || len(report.Reverts) != 1 {
		t.Fatalf("report = %+v", report)
	}
}
