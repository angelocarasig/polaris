package skills_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/proof"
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
	args := []string{"--name", "value", "--label", "Value", "--unit", "ms", "--better", "lower", "--threshold", "5", "--runs", "5", "--base", base,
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
			BaseIQR            [2]float64 `json:"base_iqr"`
			HeadIQR            [2]float64 `json:"head_iqr"`
			BaseRuns           []float64  `json:"base_runs"`
			HeadRuns           []float64  `json:"head_runs"`
		}
	}
	if err := json.Unmarshal(data, &perf); err != nil {
		t.Fatalf("perf.json %s: %v", data, err)
	}
	m := perf.Metrics
	if perf.BaseSHA != base || len(m) != 1 || m[0].Name != "value" || m[0].Better != "lower" || m[0].Runs != 5 || m[0].ThresholdPct != 5 ||
		m[0].Base != 100 || m[0].Head != 120 || m[0].BaseRange != [2]float64{100, 100} || m[0].HeadRange != [2]float64{120, 120} ||
		m[0].BaseIQR != [2]float64{100, 100} || m[0].HeadIQR != [2]float64{120, 120} || len(m[0].BaseRuns) != 5 || len(m[0].HeadRuns) != 5 {
		t.Fatalf("perf.json = %s, want base 100 and head 120 over 5 runs, with their runs and quartiles", data)
	}
	// Polaris accepts what bench.sh writes: its medians and quartiles are
	// the ones polaris proof add computes from the runs.
	var asMeta map[string]any
	if err := json.Unmarshal(data, &asMeta); err != nil {
		t.Fatal(err)
	}
	if _, err := proof.NormalizePerfMeta(asMeta); err != nil {
		t.Fatalf("polaris proof add would refuse bench.sh's perf.json: %v", err)
	}
	// Pairs run in ABBA order, so neither side always goes first.
	raw, err := os.ReadFile(filepath.Join(work, "raw", "value.json"))
	if err != nil || !strings.Contains(string(raw), `"order":["base","head","head","base","base","head","head","base","base","head"]`) ||
		!strings.Contains(string(raw), `"load"`) {
		t.Fatalf("raw runs = %s, %v; want the ABBA order and the load", raw, err)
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

// TestBenchFlagsSamplesUnderLoad records the 1-minute load with every
// sample, base and head interleaved, and flags each sample taken with the
// load over the core count, warning that the machine was contended: the
// profiler that timed beside a pilot's capture and other builds reported
// noise as numbers.
func TestBenchFlagsSamplesUnderLoad(t *testing.T) {
	f := newFakePolaris(t, false)
	repo, base := benchRepo(t)
	bin := t.TempDir()
	loadFile := filepath.Join(bin, "load")
	writeFile(t, filepath.Join(bin, "uptime"), "#!/bin/sh\necho \"10:00  up 1 day, 2 users, load averages: $(cat '"+loadFile+"') 1.00 1.00\"\n")
	if err := os.Chmod(filepath.Join(bin, "uptime"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BENCH_HIGH_LOAD", "8")
	work := filepath.Join(f.state, "profile", "ord-1", "profiler-1")
	type sample struct {
		Run      int
		Side     string
		Load     float64
		HighLoad bool `json:"high_load"`
	}
	for _, tt := range []struct {
		load    string
		flagged bool
	}{{"19.40", true}, {"2.10", false}} {
		writeFile(t, loadFile, tt.load)
		_, stderr, err := runBench(t, f, repo, "--name", "value", "--label", "Value", "--unit", "ms", "--better", "lower", "--threshold", "5",
			"--runs", "5", "--base", base, "--", "cat value.txt")
		if err != nil {
			t.Fatalf("bench.sh at load %s: %v\n%s", tt.load, err, stderr)
		}
		data, err := os.ReadFile(filepath.Join(work, "raw", "value.json"))
		if err != nil {
			t.Fatal(err)
		}
		var raw struct {
			Samples         []sample
			HighLoadSamples int `json:"high_load_samples"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("raw %s: %v", data, err)
		}
		if len(raw.Samples) != 10 {
			t.Fatalf("raw samples = %s, want 10, one per run of each side", data)
		}
		var sides []string
		for _, s := range raw.Samples {
			sides = append(sides, s.Side)
			if s.Load != 19.4 && s.Load != 2.1 || s.HighLoad != tt.flagged {
				t.Fatalf("at load %s sample %+v; want the load recorded and high_load %v", tt.load, s, tt.flagged)
			}
		}
		if got := strings.Join(sides, " "); got != "base head head base base head head base base head" {
			t.Fatalf("samples ran %q, want base and head interleaved", got)
		}
		warned := strings.Contains(stderr, "10 of 10 samples ran with the 1-minute load over 8")
		if want := 0; tt.flagged {
			want = 10
			if raw.HighLoadSamples != want || !warned {
				t.Fatalf("at load %s: %d flagged, stderr %q; want all 10 flagged and a warning", tt.load, raw.HighLoadSamples, stderr)
			}
		} else if raw.HighLoadSamples != want || warned {
			t.Fatalf("at load %s: %d flagged, stderr %q; want none", tt.load, raw.HighLoadSamples, stderr)
		}
	}
}

// TestBenchRefusals stops on a run that errors or prints no number, on
// too few runs, and on a metric with no plain label (profiler-5's on
// ALE-4 read "Idle cpu home rebase" in the PR), naming which.
func TestBenchRefusals(t *testing.T) {
	f := newFakePolaris(t, false)
	repo, base := benchRepo(t)
	for _, tt := range []struct {
		name, metric, label, runs, command, want string
	}{
		{"errors at head", "v", "V", "5", `grep -q 100 value.txt && echo 1`, "run 1 at head failed"},
		{"no number", "v", "V", "5", `echo fast`, "not a number"},
		{"too few runs", "v", "V", "3", `cat value.txt`, "at least 5"},
		{"nameless metric", "--- !", "V", "5", `cat value.txt`, "letters or digits"},
		{"no label", "idle-cpu-home-rebase", "", "5", `cat value.txt`, "no --label"},
	} {
		_, stderr, err := runBench(t, f, repo, "--name", tt.metric, "--label", tt.label, "--unit", "ms", "--better", "lower", "--threshold", "5",
			"--runs", tt.runs, "--base", base, "--", tt.command)
		if err == nil || !strings.Contains(stderr, tt.want) {
			t.Errorf("%s: %v, %q; want a refusal saying %q", tt.name, err, stderr, tt.want)
		}
		if list := runGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
			t.Fatalf("%s: bench.sh left its base checkout:\n%s", tt.name, list)
		}
	}
}

// TestInstrumentsShotChecksItsArguments refuses what is not a trace and
// a PNG path before it touches Instruments, so these run on any machine.
func TestInstrumentsShotChecksItsArguments(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("profile", "scripts", "instruments-shot.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	trace := filepath.Join(dir, "hero-main.trace")
	if err := os.Mkdir(trace, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no arguments", nil, 2, "usage: instruments-shot.sh <trace> <out.png>"},
		{"one argument", []string{trace}, 2, "usage:"},
		{"not a trace", []string{filepath.Join(dir, "notes.txt"), filepath.Join(dir, "out.png")}, 1, "is not an Instruments trace"},
		{"missing trace", []string{filepath.Join(dir, "gone.trace"), filepath.Join(dir, "out.png")}, 1, "gone.trace not found"},
		{"not a png", []string{trace, filepath.Join(dir, "out.jpg")}, 1, "does not end in .png"},
		{"missing folder", []string{trace, filepath.Join(dir, "shots", "out.png")}, 1, "shots not found"},
	} {
		cmd := exec.Command("sh", append([]string{script}, tt.args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		if code := exitCode(err); code != tt.code || !strings.Contains(stderr.String(), tt.want) {
			t.Errorf("%s: exit %d, %q; want %d saying %q", tt.name, code, stderr.String(), tt.code, tt.want)
		}
	}
}

// TestRegisterTracesRegistersAPerformancePair registers a main and branch
// capture as screenshots for the Performance section, with meta polaris
// proof add accepts, and refuses a bad argument before registering either.
func TestRegisterTracesRegistersAPerformancePair(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	f := newFakePolaris(t, false)
	script, err := filepath.Abs(filepath.Join("profile", "scripts", "register-traces.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mainShot, branchShot := filepath.Join(dir, "hero-main.png"), filepath.Join(dir, "hero-branch.png")
	writeFile(t, mainShot, "png")
	writeFile(t, branchShot, "png")
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		cmd.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=profiler-1")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stderr.String(), err
	}
	base := "65f2c6d1b29192673d8070a1b096c1503351b583"
	// The branch trace was recorded at an earlier head than the one the
	// pair is registered at, as ALE-4's was.
	earlier := "1b15f551fdd9b572a795aa0339ff6d5cd35e753d"
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no screen", []string{"--main", mainShot, "--branch", branchShot}, "no --screen"},
		{"no branch", []string{"--screen", "Cover strip", "--main", mainShot}, "both --main and --branch"},
		{"missing capture", []string{"--screen", "Cover strip", "--main", mainShot, "--branch", filepath.Join(dir, "gone.png")}, "gone.png not found"},
		{"bad result", []string{"--screen", "Cover strip", "--main", mainShot, "--branch", branchShot, "--result", "faster"}, `result "faster"`},
		{"bad commit", []string{"--screen", "Cover strip", "--main", mainShot, "--branch", branchShot, "--main-commit", "HEAD~1"}, "not a commit SHA"},
		{"bad branch commit", []string{"--screen", "Cover strip", "--main", mainShot, "--branch", branchShot, "--branch-commit", "HEAD"}, "--branch-commit \"HEAD\" is not a commit SHA"},
	} {
		if stderr, err := run(tt.args...); err == nil || !strings.Contains(stderr, tt.want) {
			t.Errorf("%s: %v, %q; want a refusal saying %q", tt.name, err, stderr, tt.want)
		}
	}
	if calls, _ := os.ReadFile(f.calls); strings.Contains(string(calls), "proof add") {
		t.Fatalf("a refused pair registered proof:\n%s", calls)
	}

	if stderr, err := run("--screen", "Cover strip, idle 20 s", "--group", "Time Profiler", "--main", mainShot, "--branch", branchShot,
		"--result", "changed", "--note", "CPU falls from 13 s to 0.2 s.", "--main-commit", base, "--branch-commit", earlier); err != nil {
		t.Fatalf("register-traces.sh: %v\n%s", err, stderr)
	}
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "proof add "+mainShot+" --kind screenshot") ||
		!strings.HasPrefix(lines[1], "proof add "+branchShot+" --kind screenshot") {
		t.Fatalf("calls = %q, want the main then the branch capture added as screenshots", lines)
	}
	traces := filepath.Join(f.state, "profile", "ord-1", "profiler-1", "traces")
	for side, want := range map[string]proof.ShotMeta{
		"main":   {Screen: "Cover strip, idle 20 s", Group: "Time Profiler", Side: "main", Section: proof.SectionPerformance, Commit: base},
		"branch": {Screen: "Cover strip, idle 20 s", Group: "Time Profiler", Side: "branch", Section: proof.SectionPerformance, Result: "changed", Note: "CPU falls from 13 s to 0.2 s.", Commit: earlier},
	} {
		path := filepath.Join(traces, "cover-strip-idle-20-s-"+side+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := proof.CheckShotMeta(m); err != nil {
			t.Errorf("polaris proof add would refuse %s: %v", data, err)
		}
		if got := proof.ReadShotMeta(m); got != want {
			t.Errorf("%s meta = %+v, want %+v", side, got, want)
		}
		if !strings.Contains(string(calls), "--meta-json "+path) {
			t.Errorf("no proof add used %s", path)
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
			"must fail at the base commit", `"$S/at-commit.sh" --copy <new test file> [--copy <another>] -- <the command, word by word>`, `RUNNER=$("$S/detect.sh")`,
			"Prefer no new test over a bad test", "Never weaken an existing assertion", "never edit product code",
			`"$S/xcresult.sh"`, "-parallel-testing-enabled NO", `"$S/gotest.sh"`, `"$S/junit.sh"`, `"$S/register.sh"`,
			"**Property-based:**", "**Fuzz:**", "**Mutation:**", "only when your brief asks",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
			"**Register only the test results.**",
			`polaris job run --name tests -- "$S/xcresult.sh"`, "polaris job wait tests", `"$P/sim.sh" down`,
			"exit 3 means still queued", `V="$(dirname "$POLARIS_BRIEF")/../../verify.sh"`, "`verify.sh`'s total line",
		},
		"profile/SKILL.md": {
			"**You never edit product code.**", `"$S/bench.sh"`, "--threshold", "at least 5", "alternating",
			"Write down the claim", "`uptime`",
			"never `git worktree`, which Polaris refuses", `git archive <sha> | tar -x -C "$POLARIS_SCRATCH/src-<sha>"`,
			"**Why not double?**", "**Was it tuned?**", "**Did it break limits?**", "**Did it error?**",
			"**Does it reproduce?**", "**Does it matter?**", "**Did it even happen?**",
			"`inconclusive`", "--kind perf", `R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
			"install each side's app inside the measured command", "Never paste text from your brief into `--setup` or the command",
			"interquartile range",
			"**interleaved** in alternating pairs", "Never measure one side's runs and then the other's",
			"**each sample's 1-minute load**", "(`high_load`)", "**A flagged sample means a contended machine:**",
			"**Measure alone:**", "more than one sample a side ran under high load",
			"`SIM_EXCLUSIVE=1 sim.sh up`", "`polaris sim acquire --wait --exclusive`", "Build first, without a lease",
			"release it (`sim.sh down`) the moment the samples are in",
			`polaris job run --name bench-<metric> -- "$S/bench.sh"`, "polaris job wait bench-<metric>",
			"**For each metric you measured with an Instruments template, capture one base/head pair** of the clearest screen",
			"**Time Profiler, record the same duration on both sides**",
			"after measuring, with the exclusive lease already released", "needs no simulator",
			`"$S/instruments-shot.sh" <base>.trace`, `"$S/register-traces.sh" --screen`, "**A capture is optional proof.**",
			"**Pass both `--main-commit` and `--branch-commit`**", "never name the commit only in the note",
			"`--label` is required",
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
	// The verifiers wait on jobs and leases, never on a foreground command
	// past Claude's 10-minute Bash limit or a sleep: the pilot's capture
	// was cut off at 10 minutes, and the tester slept while queued.
	for _, path := range []string{"pilot/SKILL.md", "test/SKILL.md", "profile/SKILL.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range []string{"**Long commands and waiting.** No foreground command runs over 8 minutes",
			"`polaris job run --name <name> -- <command>`", "`polaris job wait <name>` as one Bash call with `timeout: 600000`",
			"again while it exits 3 (still running)", "**Never `sleep` to wait**", "`$POLARIS_SCRATCH`, never in `/tmp`"} {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s no longer contains %q", path, needle)
			}
		}
		for _, gone := range []string{"trap '\"$V/sim.sh\" down' EXIT", `"$S/sim.sh" up && "$S/build.sh"`, "Give the command a long timeout"} {
			if strings.Contains(string(data), gone) {
				t.Errorf("%s still says %q", path, gone)
			}
		}
	}
	// R is the report path only, never the runner.
	if data, err := os.ReadFile("test/SKILL.md"); err == nil && strings.Contains(string(data), "\n"+`R=$("$S/detect.sh")`) {
		t.Error("test/SKILL.md still names the runner R, the report path's name")
	}
}

// TestAtCommitRunsAtAnyCommit is the script the tester and the chronicler
// share: it copies files into a throwaway checkout of a commit and runs a
// command there, exiting as the command did. The tester shows a new test
// fails at the base; the chronicler shows a new check fails on the commit
// with the mistake and passes at HEAD. The checkout is removed however it
// ends, and a missing file stops it with 125.
func TestAtCommitRunsAtAnyCommit(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	repo := auditRepo(t)
	writeFile(t, filepath.Join(repo, "feature.sh"), "echo old\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	base := runGit(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, "feature.sh"), "echo new\n")
	if err := os.MkdirAll(filepath.Join(repo, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "tests", "feature_test.sh"), "[ \"$(sh feature.sh)\" = new ] || { echo 'want new'; exit 1; }\n")
	// The chronicler's new check: a lint that bans the old output.
	writeFile(t, filepath.Join(repo, "lint.sh"), "! grep -n 'echo old' feature.sh || { echo 'echo old: say new instead (see feature.sh)'; exit 1; }\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "feat: say new")

	f := newFakePolaris(t, false)
	script, err := filepath.Abs(filepath.Join("test", "scripts", "at-commit.sh"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	run := func(args ...string) (string, string, int) {
		cmd := exec.Command("bash", append([]string{script}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_WORKTREE="+repo, "TMPDIR="+tmp)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), exitCode(err)
	}
	clean := func() {
		t.Helper()
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
			t.Fatalf("at-commit.sh left %d entries in TMPDIR", len(entries))
		}
		if list := runGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
			t.Fatalf("at-commit.sh left a worktree:\n%s", list)
		}
	}

	// The tester: the new test fails at the base.
	out, stderr, code := run("--commit", base, "--copy", "tests/feature_test.sh", "--", "sh", "tests/feature_test.sh")
	if code != 1 || !strings.Contains(out, "want new") || !strings.Contains(stderr, "exited 1 at "+base[:7]) {
		t.Fatalf("at the base: exit %d, %q, %q; want the test failing there", code, out, stderr)
	}
	clean()

	// The chronicler: the new check fails on the mistake and passes at HEAD.
	out, _, code = run("--commit", base, "--copy", "lint.sh", "--", "sh", "lint.sh")
	if code != 1 || !strings.Contains(out, "say new instead") {
		t.Fatalf("check on the mistake: exit %d, %q; want it failing with its message", code, out)
	}
	if _, stderr, code := run("--commit", "HEAD", "--copy", "lint.sh", "--", "sh", "lint.sh"); code != 0 {
		t.Fatalf("check at HEAD: exit %d, %q; want it passing", code, stderr)
	}
	clean()

	// The command's words reach it as given: spaces and quotes inside one
	// word stay in that word.
	if _, stderr, code := run("--commit", "HEAD", "--", "sh", "-c", `test "$1" = "it's a b"`, "_", "it's a b"); code != 0 {
		t.Fatalf("a quoted argument: exit %d, %q; want it passed whole", code, stderr)
	}
	clean()

	if _, stderr, code := run("--commit", base, "--copy", "tests/missing_test.sh", "--", "true"); code != 125 || !strings.Contains(stderr, "missing_test.sh") {
		t.Fatalf("a missing file: exit %d, %q; want 125 naming it", code, stderr)
	}
	// With no --commit it takes the order's base; this one has none.
	if _, stderr, code := run("--copy", "lint.sh", "--", "true"); code != 125 || !strings.Contains(stderr, "no --commit") {
		t.Fatalf("no commit anywhere: exit %d, %q; want 125", code, stderr)
	}
	clean()
}
