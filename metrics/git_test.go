package metrics

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
)

func TestMonthsEndsAtNow(t *testing.T) {
	got := Months(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), 3)
	if want := []string{"2026-10", "2026-11", "2026-12"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Months = %v, want %v", got, want)
	}
	if got := Months(time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC), 3); !reflect.DeepEqual(got, []string{"2025-12", "2026-01", "2026-02"}) {
		t.Fatalf("Months across a year = %v", got)
	}
}

// TestRevertsPerMonth counts the base branch's commits and reverts by
// month: a revert is a `Revert "…"` commit or one whose body says it
// reverts a commit.
func TestRevertsPerMonth(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-09-10T10:00:00Z", map[string]string{"a.txt": "a"}, "feat: a")
	r.commit("2026-09-20T10:00:00Z", map[string]string{"b.txt": "b"}, "feat: b")
	c := r.commit("2026-10-05T10:00:00Z", map[string]string{"c.txt": "c"}, "feat: c")
	r.commit("2026-10-06T10:00:00Z", map[string]string{"c.txt": ""}, `Revert "feat: c"`, "This reverts commit "+c+".")
	r.commit("2026-10-07T10:00:00Z", map[string]string{"d.txt": "d"}, "fix: d")
	e := r.commit("2026-11-02T10:00:00Z", map[string]string{"e.txt": "e"}, "feat: e")
	r.commit("2026-11-03T10:00:00Z", map[string]string{"e.txt": ""}, "fix: undo e, it broke launch", "This reverts commit "+e+".")

	got, err := Reverts(context.Background(), r.dir, "main", []string{"2026-08", "2026-09", "2026-10", "2026-11"})
	if err != nil {
		t.Fatal(err)
	}
	want := []RevertMonth{
		{Month: "2026-08", Commits: 0, Reverts: 0},
		{Month: "2026-09", Commits: 2, Reverts: 0},
		{Month: "2026-10", Commits: 3, Reverts: 1},
		{Month: "2026-11", Commits: 2, Reverts: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Reverts = %+v\nwant %+v", got, want)
	}
}

// TestMonthEndsSampleTheLastCommitOfEachMonth picks, per month, the base
// branch's last commit at or before the month's end, and skips months
// before the first commit.
func TestMonthEndsSampleTheLastCommitOfEachMonth(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-09-10T10:00:00Z", nil, "feat: a")
	sep := r.commit("2026-09-30T23:00:00Z", nil, "feat: b")
	oct := r.commit("2026-10-07T10:00:00Z", nil, "fix: c")

	got, err := MonthEnds(context.Background(), r.dir, "main", []string{"2026-08", "2026-09", "2026-10", "2026-11"})
	if err != nil {
		t.Fatal(err)
	}
	want := []MonthSHA{{Month: "2026-09", SHA: sep}, {Month: "2026-10", SHA: oct}, {Month: "2026-11", SHA: oct}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MonthEnds = %+v\nwant %+v", got, want)
	}
}

// TestLintRulesAtCommit counts, at a commit, the rules each lint config
// turns on: swift-format and eslint/oxlint rules set on, swiftlint's
// opted-in and custom rules, golangci-lint's enabled linters, and the
// [enforce] ratchet patterns, defaults included when the config sets none.
func TestLintRulesAtCommit(t *testing.T) {
	r := newFixtureRepo(t)
	sep := r.commit("2026-09-10T10:00:00Z", map[string]string{
		".swift-format":        `{"version": 1, "rules": {"AlwaysUseLowerCamelCase": true, "NeverForceUnwrap": false, "UseEarlyExits": true}}`,
		".polaris/config.toml": "mode = \"auto\"\n",
		"App/Reader.swift":     "let x = 1\n",
	}, "feat: a")
	oct := r.commit("2026-10-10T10:00:00Z", map[string]string{
		".swiftlint.yml":    "opt_in_rules:\n  - empty_count\ncustom_rules:\n  no_async_after:\n    regex: 'asyncAfter'\n    message: 'await the task instead'\n  no_sleep:\n    regex: 'Task.sleep'\n",
		"ui/.oxlintrc.json": `{"rules": {"no-console": "error", "eqeqeq": "off", "no-restricted-syntax": ["warn", {"selector": "X"}], "no-debugger": 0}}`,
		".golangci.yml":     "linters:\n  enable:\n    - errcheck\n    - govet\n",
		".polaris/config.toml": "mode = \"auto\"\n\n[[enforce.ratchet]]\nname = \"asyncAfter\"\npattern = 'asyncAfter\\('\nglob = \"*.swift\"\n\n" +
			"[[enforce.ratchet]]\nname = \"sleep\"\npattern = 'sleep\\('\nglob = \"*.swift\"\n",
	}, "feat: rules")
	none := r.commit("2026-11-10T10:00:00Z", map[string]string{".swift-format": "", ".swiftlint.yml": "", "ui/.oxlintrc.json": "", ".golangci.yml": "", ".polaris/config.toml": ""}, "chore: no lint")

	for _, tt := range []struct {
		sha  string
		want []SourceCount
	}{
		{sep, []SourceCount{{Source: "swift-format", Count: 2}, {Source: "ratchet", Count: len(config.DefaultRatchetPatterns())}}},
		{oct, []SourceCount{{Source: "swift-format", Count: 2}, {Source: "swiftlint", Count: 3}, {Source: "eslint/oxlint", Count: 2}, {Source: "golangci-lint", Count: 2}, {Source: "ratchet", Count: 2}}},
		{none, []SourceCount{}},
	} {
		got, warnings, err := LintRules(context.Background(), r.dir, tt.sha)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tt.want) || len(warnings) != 0 {
			t.Errorf("LintRules at %s = %+v, %v\nwant %+v and no warnings", tt.sha[:7], got, warnings, tt.want)
		}
	}
}

// TestLintRulesReadEveryConfigItCan counts rules in JSON with comments and
// trailing commas, as oxlint and eslint accept, and in a YAML .eslintrc; a
// config that still will not parse is skipped with a warning naming it,
// and the others are counted.
func TestLintRulesReadEveryConfigItCan(t *testing.T) {
	r := newFixtureRepo(t)
	sha := r.commit("2026-10-10T10:00:00Z", map[string]string{
		".swift-format": `{"rules": {"UseEarlyExits": true}}`,
		"ui/.oxlintrc.json": `{
  // Polaris's own UI config has comments like this.
  "rules": {
    /* a block comment */
    "no-console": "error", // and a trailing one
    "eqeqeq": "off",
    "no-debugger": ["warn", {"url": "https://example.com/a//b"}],
  },
}
`,
		"web/.eslintrc.yml":  "rules:\n  no-alert: error\n  no-eval: off\n  curly: [warn, all]\n",
		"api/.eslintrc.json": `{"rules": {"no-var": "error"`,
	}, "feat: configs")

	got, warnings, err := LintRules(context.Background(), r.dir, sha)
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceCount{{Source: "swift-format", Count: 1}, {Source: "eslint/oxlint", Count: 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LintRules = %+v, want %+v: the oxlint JSONC (2) and the YAML eslintrc (2)", got, want)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "api/.eslintrc.json") || !strings.Contains(warnings[0], "skipped") {
		t.Fatalf("warnings = %q, want one naming the broken api/.eslintrc.json as skipped", warnings)
	}
}

// TestGitCallsReadTheRefAsARef refuses a ref that looks like an option,
// rather than letting git act on it.
func TestGitCallsReadTheRefAsARef(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-10-10T10:00:00Z", map[string]string{"a.txt": "a"}, "feat: a")
	months := []string{"2026-10"}
	if _, err := MonthEnds(context.Background(), r.dir, "--all", months); err == nil {
		t.Fatal("MonthEnds read --all as an option, not a ref")
	}
	if _, err := Reverts(context.Background(), r.dir, "--all", months); err == nil {
		t.Fatal("Reverts read --all as an option, not a ref")
	}
}

// TestRatchetCountsAtCommit counts each ratchet pattern at a commit.
func TestRatchetCountsAtCommit(t *testing.T) {
	r := newFixtureRepo(t)
	sep := r.commit("2026-09-10T10:00:00Z", map[string]string{
		"App/Reader.swift": "DispatchQueue.main.asyncAfter(deadline: .now()) {}\nDispatchQueue.main.asyncAfter(deadline: .now()) {}\n",
		"App/Feed.swift":   "try? await Task.sleep(for: .seconds(1))\n",
		"README.md":        "asyncAfter( in prose is not code\n",
	}, "feat: a")
	oct := r.commit("2026-10-10T10:00:00Z", map[string]string{"App/Reader.swift": "await loader.load()\n"}, "fix: await")

	patterns := config.DefaultRatchetPatterns()
	for _, tt := range []struct {
		sha  string
		want []NamedCount
	}{
		{sep, []NamedCount{{Name: "asyncAfter", Count: 2}, {Name: "Task.sleep", Count: 1}, {Name: "discarded try?", Count: 1}}},
		{oct, []NamedCount{{Name: "asyncAfter", Count: 0}, {Name: "Task.sleep", Count: 1}, {Name: "discarded try?", Count: 1}}},
	} {
		got, err := Ratchets(context.Background(), r.dir, tt.sha, patterns)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Ratchets at %s = %+v\nwant %+v", tt.sha[:7], got, tt.want)
		}
	}
}

// commentScript is the audit's comment check, as the dashboard runs it.
func commentScript(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "library", "skills", "audit", "scripts", "comments.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// TestCommentsAtCommit counts the comment lines the audit's comment check
// finds in the whole tree at a commit, whatever is checked out or left
// uncommitted.
func TestCommentsAtCommit(t *testing.T) {
	r := newFixtureRepo(t)
	sep := r.commit("2026-09-10T10:00:00Z", map[string]string{
		"main.go":   "package main\n\n// a comment\nfunc main() {} // another\n",
		"run.sh":    "#!/bin/sh\necho 'not # a comment'\n",
		"README.md": "# Heading, not a comment\n",
	}, "feat: a")
	oct := r.commit("2026-10-10T10:00:00Z", map[string]string{"run.sh": "#!/bin/sh\n# says why\necho hi\n"}, "fix: b")
	// Uncommitted work is not the commit's.
	if err := os.WriteFile(filepath.Join(r.dir, "new.go"), []byte("package main\n// not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git("checkout", "-q", sep)

	for _, tt := range []struct {
		sha  string
		want int
	}{{sep, 2}, {oct, 3}} {
		got, err := Comments(context.Background(), r.dir, tt.sha, commentScript(t))
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("Comments at %s = %d, want %d", tt.sha[:7], got, tt.want)
		}
	}
}
