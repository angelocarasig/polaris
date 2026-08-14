package enforce

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func TestCountMatchesPerFile(t *testing.T) {
	patterns, err := compilePatterns(config.DefaultRatchetPatterns())
	if err != nil {
		t.Fatalf("compile seeds: %v", err)
	}
	files := []sourceFile{
		{Path: "App/Reader.swift", Content: []byte(strings.Join([]string{
			"DispatchQueue.main.asyncAfter(deadline: .now() + 1) {",
			"  try? store.save()",
			"  _ = try? decoder.decode(T.self, from: data)",
			"  let page = try? decoder.decode(Page.self, from: data)",
			"}",
			"try await Task.sleep(nanoseconds: 1)",
		}, "\n"))},
		{Path: "App/Other.swift", Content: []byte("queue.asyncAfter(deadline: .now()) {}\n")},
		{Path: "Docs/notes.md", Content: []byte("asyncAfter( is banned\n")},
	}

	got := countFiles(patterns, files)
	want := map[string]map[string]int{
		"asyncAfter":     {"App/Reader.swift": 1, "App/Other.swift": 1},
		"Task.sleep":     {"App/Reader.swift": 1},
		"discarded try?": {"App/Reader.swift": 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counts = %v, want %v", got, want)
	}
}

func TestGlobMatchesBaseNameOrPath(t *testing.T) {
	tests := []struct {
		glob, path string
		want       bool
	}{
		{"*.swift", "App/Screens/Reader.swift", true},
		{"*.swift", "Reader.swift", true},
		{"*.swift", "App/Reader.m", false},
		{"App/*.swift", "App/Reader.swift", true},
		{"App/*.swift", "App/Screens/Reader.swift", false},
		// ** matches any number of directories, none included.
		{"App/**/*.swift", "App/Reader.swift", true},
		{"App/**/*.swift", "App/Screens/Reader/View.swift", true},
		{"App/**/*.swift", "Other/Reader.swift", false},
		{"**/*.swift", "Reader.swift", true},
		{"**/*.swift", "App/Screens/Reader.swift", true},
		{"App/**", "App/Screens/Reader.swift", true},
		{"App/**", "Other/Reader.swift", false},
		{"**/Tests/*.swift", "App/Tests/ReaderTests.swift", true},
		{"**/Tests/*.swift", "App/Tests/Unit/ReaderTests.swift", false},
	}
	for _, tt := range tests {
		if got := globMatch(tt.glob, tt.path); got != tt.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tt.glob, tt.path, got, tt.want)
		}
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRatchetFailsWhenACountRises runs the ratchet against a real
// repository: the base commit has one asyncAfter, and the working tree adds
// one to a tracked file and one in a new untracked file.
func TestRatchetFailsWhenACountRises(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	writeFile(t, filepath.Join(repo, "App", "Reader.swift"), "queue.asyncAfter(deadline: x) {}\n")
	writeFile(t, filepath.Join(repo, "App", "Gone.swift"), "queue.asyncAfter(deadline: y) {}\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	base := git(t, repo, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(repo, "App", "Reader.swift"), "queue.asyncAfter(deadline: x) {}\nlet a = 1\nqueue.asyncAfter(deadline: z) {}\n")
	writeFile(t, filepath.Join(repo, "App", "New.swift"), "queue.asyncAfter(deadline: w) {}\n")
	if err := os.Remove(filepath.Join(repo, "App", "Gone.swift")); err != nil {
		t.Fatal(err)
	}

	baseline := filepath.Join(t.TempDir(), "state", "ratchet.json")
	r := Ratchet{
		Patterns:     []config.RatchetPattern{{Name: "asyncAfter", Pattern: `\.asyncAfter\(`, Glob: "*.swift"}},
		Dir:          repo,
		BaselinePath: baseline,
	}
	report, err := r.Check(context.Background(), base)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !report.Failed() {
		t.Fatalf("report = %+v, want a failure", report)
	}
	want := []Result{{
		Name: "asyncAfter", Base: 2, Current: 3,
		Rose: []FileRise{
			{Path: "App/New.swift", Base: 0, Current: 1, Lines: []int{1}},
			{Path: "App/Reader.swift", Base: 1, Current: 2, Lines: []int{1, 3}},
		},
	}}
	if !reflect.DeepEqual(report.Results, want) {
		t.Fatalf("results = %+v, want %+v", report.Results, want)
	}
	var out bytes.Buffer
	report.Write(&out)
	for _, line := range []string{"asyncAfter: 2 -> 3", "App/Reader.swift:1", "App/Reader.swift:3", "App/New.swift:1"} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("report output %q, want %q", out.String(), line)
		}
	}

	// The baseline is kept per base commit and per pattern.
	data, err := os.ReadFile(baseline)
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	var stored baselineFile
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("decode baseline: %v", err)
	}
	entry := stored.Baselines[base]["asyncAfter"]
	if entry.Pattern != `\.asyncAfter\(` || entry.Glob != "*.swift" ||
		!reflect.DeepEqual(entry.Files, map[string]int{"App/Reader.swift": 1, "App/Gone.swift": 1}) {
		t.Fatalf("baseline entry = %+v", entry)
	}

	// Taking the additions out passes.
	writeFile(t, filepath.Join(repo, "App", "Reader.swift"), "queue.asyncAfter(deadline: x) {}\n")
	if err := os.Remove(filepath.Join(repo, "App", "New.swift")); err != nil {
		t.Fatal(err)
	}
	report, err = r.Check(context.Background(), base)
	if err != nil {
		t.Fatalf("Check after fix: %v", err)
	}
	if report.Failed() {
		t.Fatalf("report = %+v, want a pass", report)
	}
}

// TestRatchetBaselineFollowsThePattern recounts the base when a pattern
// changes, instead of comparing against counts of a different pattern.
func TestRatchetBaselineFollowsThePattern(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	writeFile(t, filepath.Join(repo, "a.swift"), "Task.sleep(1)\nTask.sleep(2)\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	base := git(t, repo, "rev-parse", "HEAD")

	baseline := filepath.Join(t.TempDir(), "ratchet.json")
	stale := baselineFile{Baselines: map[string]map[string]baselineEntry{
		base: {"sleep": {Pattern: "never-matches", Glob: "*.swift", Files: map[string]int{}}},
	}}
	data, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, baseline, string(data))

	r := Ratchet{
		Patterns:     []config.RatchetPattern{{Name: "sleep", Pattern: `Task\.sleep\(`, Glob: "*.swift"}},
		Dir:          repo,
		BaselinePath: baseline,
	}
	report, err := r.Check(context.Background(), base)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if report.Failed() || report.Results[0].Base != 2 || report.Results[0].Current != 2 {
		t.Fatalf("results = %+v, want base 2 and current 2", report.Results)
	}
}

func TestRatchetUnknownBaseCommit(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	r := Ratchet{Patterns: config.DefaultRatchetPatterns(), Dir: repo, BaselinePath: filepath.Join(t.TempDir(), "r.json")}
	_, err := r.Check(context.Background(), "0123456789abcdef0123456789abcdef01234567")
	if err == nil || !strings.Contains(err.Error(), "list files at base commit 0123456789ab") {
		t.Fatalf("err = %v, want the base commit named", err)
	}
}
