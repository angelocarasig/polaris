package skills_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// benchRepo is a repository whose base commit's value.txt holds 100 and
// whose head's holds 120, so a measurement that reads it tells the two
// checkouts apart.
func benchRepo(t *testing.T) (repo, base string) {
	t.Helper()
	repo = auditRepo(t)
	writeFile(t, filepath.Join(repo, "value.txt"), "100\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base = runGit(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, "value.txt"), "120\n")
	runGit(t, repo, "commit", "-q", "-am", "perf: change the value")
	return repo, base
}

func runBench(t *testing.T, f fakePolaris, repo string, args ...string) (string, string, error) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	script, err := filepath.Abs(filepath.Join("profile", "scripts", "bench.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=profiler-1",
		"POLARIS_WORKTREE="+repo, "TMPDIR="+t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	return stdout.String(), stderr.String(), err
}

// TestBenchMeasuresBaseAndHeadAlike runs one measurement at the base
// commit, in a throwaway checkout, and at head, alternating, after the
// same setup in each, and appends the metric (medians, ranges, runs) to
// perf.json for polaris proof add --kind perf. The raw runs record the
// alternation and the machine's load.
func TestBenchMeasuresBaseAndHeadAlike(t *testing.T) {
	f := newFakePolaris(t, false)
	repo, base := benchRepo(t)
	args := []string{"--name", "value", "--unit", "ms", "--better", "lower", "--threshold", "5", "--runs", "5", "--base", base,
		"--setup", "printf built > built.txt", "--", "test -f built.txt && cat value.txt"}
	if _, stderr, err := runBench(t, f, repo, args...); err != nil {
		t.Fatalf("bench.sh: %v\n%s", err, stderr)
	}
	work := filepath.Join(f.state, "profile", "ord-1", "profiler-1")
	data, err := os.ReadFile(filepath.Join(work, "perf.json"))
	if err != nil {
		t.Fatal(err)
	}
	var perf struct {
		BaseSHA string `json:"base_sha"`
		Metrics []struct {
			Name, Unit, Better string
			Runs               int
			ThresholdPct       float64 `json:"threshold_pct"`
			Base, Head         float64
			BaseRange          [2]float64 `json:"base_range"`
			HeadRange          [2]float64 `json:"head_range"`
		}
	}
	if err := json.Unmarshal(data, &perf); err != nil {
		t.Fatalf("perf.json %s: %v", data, err)
	}
	m := perf.Metrics
	if perf.BaseSHA != base || len(m) != 1 || m[0].Name != "value" || m[0].Better != "lower" || m[0].Runs != 5 || m[0].ThresholdPct != 5 ||
		m[0].Base != 100 || m[0].Head != 120 || m[0].BaseRange != [2]float64{100, 100} || m[0].HeadRange != [2]float64{120, 120} {
		t.Fatalf("perf.json = %s, want base 100 and head 120 over 5 runs", data)
	}
	raw, err := os.ReadFile(filepath.Join(work, "raw", "value.json"))
	if err != nil || !strings.Contains(string(raw), `"order":["base","head","base","head","base","head","base","head","base","head"]`) ||
		!strings.Contains(string(raw), `"load"`) {
		t.Fatalf("raw runs = %s, %v; want the alternation and the load", raw, err)
	}
	if list := runGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
		t.Fatalf("bench.sh left its base checkout:\n%s", list)
	}

	// A second metric appends to the same file.
	args[1] = "again"
	if _, stderr, err := runBench(t, f, repo, args...); err != nil {
		t.Fatalf("bench.sh again: %v\n%s", err, stderr)
	}
	data, _ = os.ReadFile(filepath.Join(work, "perf.json"))
	if err := json.Unmarshal(data, &perf); err != nil || len(perf.Metrics) != 2 {
		t.Fatalf("perf.json after a second metric = %s", data)
	}
}

// TestBenchRefusals stops on a run that errors or prints no number, and
// on too few runs, naming which.
func TestBenchRefusals(t *testing.T) {
	f := newFakePolaris(t, false)
	repo, base := benchRepo(t)
	for _, tt := range []struct {
		name, runs, command, want string
	}{
		{"errors at head", "5", `grep -q 100 value.txt && echo 1`, "run 1 at head failed"},
		{"no number", "5", `echo fast`, "not a number"},
		{"too few runs", "3", `cat value.txt`, "at least 5"},
	} {
		_, stderr, err := runBench(t, f, repo, "--name", "v", "--unit", "ms", "--better", "lower", "--threshold", "5",
			"--runs", tt.runs, "--base", base, "--", tt.command)
		if err == nil || !strings.Contains(stderr, tt.want) {
			t.Errorf("%s: %v, %q; want a refusal saying %q", tt.name, err, stderr, tt.want)
		}
		if list := runGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
			t.Fatalf("%s: bench.sh left its base checkout:\n%s", tt.name, list)
		}
	}
}

// TestTestAndProfileContracts pins the tester and the profiler: the
// tester writes behaviour tests that fail at the base, keeps the runners,
// and runs heavier modes only when asked; the profiler measures base and
// head alike and answers the benchmark checklist before claiming a number.
func TestTestAndProfileContracts(t *testing.T) {
	want := map[string][]string{
		"test/SKILL.md": {
			"Assert what the code's users can observe", "**Break the behavior:**", "**Change the internals:**",
			"must fail at the base commit", `git worktree add --detach "$T" "$B"`,
			"Prefer no new test over a bad test", "Never weaken an existing assertion", "never edit product code",
			`"$S/xcresult.sh"`, "-parallel-testing-enabled NO", `"$S/gotest.sh"`, `"$S/junit.sh"`, `"$S/register.sh"`,
			"**Property-based:**", "**Fuzz:**", "**Mutation:**", "only when your brief asks",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
		},
		"profile/SKILL.md": {
			"**You never edit product code.**", `"$S/bench.sh"`, "--threshold", "at least 5", "alternating",
			"Write down the claim", "`uptime`",
			"**Why not double?**", "**Was it tuned?**", "**Did it break limits?**", "**Did it error?**",
			"**Does it reproduce?**", "**Does it matter?**", "**Did it even happen?**",
			"`inconclusive`", "--kind perf", `R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
		},
		"NOTICE.md": {
			"`test`: `tdd` and `principle-test-behavior-not-implementation`", "`profile`: `benchmark-checklist`",
		},
	}
	for path, needles := range want {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s no longer contains %q", path, needle)
			}
		}
	}
}
