package skills_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runA11y runs pilot's a11y.sh for screen as agent pilot-1 of order ord-1,
// against a fake axe that answers describe-ui with page1.json, and with
// page2.json when asked for a later row offset, exiting with $AXE_EXIT as
// AXe does on an error. env is added last, so it can override any of it.
// It returns the output, the exit error and the axe calls.
func runA11y(t *testing.T, pages, screen string, env ...string) (stdout, stderr string, err error, calls string) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, lookErr := exec.LookPath(tool); lookErr != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	f := newFakePolaris(t, true)
	work := filepath.Join(f.state, "pilot", "ord-1", "pilot-1")
	if mkErr := os.MkdirAll(work, 0o755); mkErr != nil {
		t.Fatal(mkErr)
	}
	writeFile(t, filepath.Join(work, "udid"), "SIM-UDID\n")
	dir := t.TempDir()
	log := filepath.Join(dir, "axe.log")
	axe := filepath.Join(dir, "axe")
	writeFile(t, axe, "#!/bin/sh\n"+
		"echo \"$*\" >>'"+log+"'\n"+
		"case \"$*\" in\n"+
		"*--row-offset*) cat '"+filepath.Join(pages, "page2.json")+"' ;;\n"+
		"*) cat '"+filepath.Join(pages, "page1.json")+"' ;;\n"+
		"esac\n"+
		"[ -n \"${AXE_STDERR:-}\" ] && echo \"$AXE_STDERR\" >&2\n"+
		"exit \"${AXE_EXIT:-0}\"\n")
	if chmodErr := os.Chmod(axe, 0o755); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	script, absErr := filepath.Abs(filepath.Join("pilot", "scripts", "a11y.sh"))
	if absErr != nil {
		t.Fatal(absErr)
	}
	cmd := exec.Command("bash", script, screen)
	cmd.Dir = t.TempDir()
	cmd.Env = append(append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=pilot-1", "AXE="+axe), env...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	data, _ := os.ReadFile(log)
	if err == nil || exitCode(err) == 1 {
		saved, readErr := os.ReadFile(filepath.Join(work, "a11y", screen+".txt"))
		if readErr != nil || string(saved) != so.String() {
			t.Fatalf("saved findings = %q, %v; want the printed ones", saved, readErr)
		}
	}
	return so.String(), se.String(), err, string(data)
}

// TestPilotA11yFindsUnlabeledControls lists every control on the screen,
// across pages of the capture, that a user can act on but VoiceOver has
// no label to read, each with a finding id that stays the same between
// runs: the control's accessibility id, or its role and place when it has
// none.
func TestPilotA11yFindsUnlabeledControls(t *testing.T) {
	pages, err := filepath.Abs(filepath.Join("pilot", "testdata", "a11y"))
	if err != nil {
		t.Fatal(err)
	}
	out, stderr, err, calls := runA11y(t, pages, "library.main.populated")
	if exitCode(err) != 1 {
		t.Fatalf("a11y.sh exit = %v, want 1 for findings\n%s", err, stderr)
	}
	want, readErr := os.ReadFile(filepath.Join(pages, "want.txt"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if out != string(want) {
		t.Fatalf("findings:\n%s\nwant:\n%s", out, want)
	}
	for _, call := range []string{
		"describe-ui --agent --view full --udid SIM-UDID",
		"describe-ui --agent --view full --udid SIM-UDID --snapshot-id SNAP-1 --row-offset 4",
	} {
		if !strings.Contains(calls, call+"\n") {
			t.Fatalf("axe calls:\n%s\nwant %q", calls, call)
		}
	}

	// AXe's stderr stays out of the JSON a11y.sh reads.
	out, stderr, err, _ = runA11y(t, pages, "library.main.populated", "AXE_STDERR=warning: slow accessibility read")
	if exitCode(err) != 1 || out != string(want) {
		t.Fatalf("with AXe writing to stderr: exit %v, %q\n%s; want the same findings", err, out, stderr)
	}
}

func TestPilotA11yCleanAndFailedReads(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "page1.json"),
		`{"didError":false,"data":{"capture":{"snapshotID":"S","targets":["e1|tap|button|Save||SaveButton"]}}}`)
	if out, stderr, err, _ := runA11y(t, dir, "settings.main"); err != nil || out != "" || !strings.Contains(stderr, "every control") {
		t.Fatalf("clean screen = %v, %q, %q; want no findings and exit 0", err, out, stderr)
	}

	// AXe prints the error envelope and exits non-zero.
	writeFile(t, filepath.Join(dir, "page1.json"), `{"didError":true,"error":{"code":"snapshotMissing","message":"no app on screen"}}`)
	if _, stderr, err, _ := runA11y(t, dir, "settings.main", "AXE_EXIT=1"); exitCode(err) != 2 || !strings.Contains(stderr, "no app on screen") {
		t.Fatalf("failed read = %v, %q; want exit 2 with AXe's message", err, stderr)
	}

	// A project without [proof.ios] is a config failure, not a finding.
	noIOS := newFakePolaris(t, false)
	if _, stderr, err, _ := runA11y(t, dir, "settings.main", "POLARIS_BIN="+noIOS.bin); exitCode(err) != 2 || !strings.Contains(stderr, "[proof.ios]") {
		t.Fatalf("no [proof.ios] = %v, %q; want exit 2", err, stderr)
	}

	if _, stderr, err, _ := runA11y(t, dir, "../escape"); exitCode(err) != 2 || !strings.Contains(stderr, "screen name") {
		t.Fatalf("unsafe screen name = %v, %q; want a refusal", err, stderr)
	}
}

// TestPilotDemoStartsFromLaunch relaunches the built app before it
// records, so a recording made on the simulator the pilot explored with
// starts where the flow expects: at launch.
func TestPilotDemoStartsFromLaunch(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	f := newFakePolaris(t, true)
	work := filepath.Join(f.state, "pilot", "ord-1", "pilot-1")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, "udid"), "SIM-UDID\n")
	writeFile(t, filepath.Join(work, "bundle_id"), "com.example.app\n")
	flow := filepath.Join(t.TempDir(), "filter.txt")
	writeFile(t, flow, "tap --id FilterButton --wait-timeout 5\n# screenshot: filter-open\n")

	bin := t.TempDir()
	log := filepath.Join(bin, "calls.log")
	writeFile(t, filepath.Join(bin, "xcrun"), "#!/bin/sh\necho \"xcrun $*\" >>'"+log+"'\n")
	writeFile(t, filepath.Join(bin, "axe"), "#!/bin/sh\necho \"axe $*\" >>'"+log+"'\n"+
		"out=\"\" prev=\"\"\nfor a; do [ \"$prev\" = --output ] && out=$a; prev=$a; done\n"+
		"case \"$1\" in\nrecord-video) printf raw >\"$out\"; exec sleep 3 ;;\nscreenshot) printf png >\"$out\" ;;\nesac\n")
	for _, name := range []string{"xcrun", "axe"} {
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs(filepath.Join("pilot", "scripts", "demo.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, flow)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "POLARIS_BIN="+f.bin,
		"POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=pilot-1", "PILOT_READY_TIMEOUT=5")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("demo.sh: %v\n%s", err, out)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(data)
	order := []string{"xcrun simctl terminate SIM-UDID com.example.app", "xcrun simctl launch SIM-UDID com.example.app", "axe displays", "axe record-video"}
	at := 0
	for _, call := range order {
		i := strings.Index(calls[at:], call)
		if i < 0 {
			t.Fatalf("calls:\n%s\nwant %q, in the order %q", calls, call, order)
		}
		at += i + len(call)
	}
}

// TestPilotRegisterShots runs pilot's register.sh: the demo with its title
// and caption, then each main and branch shot and each sequence frame as a
// screenshot of its own, with its row in --meta-json. A shots.json that is
// wrong in any way registers nothing.
func TestPilotRegisterShots(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	f := newFakePolaris(t, true)
	work := filepath.Join(f.state, "pilot", "ord-1", "pilot-1")
	if err := os.MkdirAll(filepath.Join(work, "screens"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, "demo.mp4"), "mp4")
	writeFile(t, filepath.Join(work, "screens.txt"), "loading\nstrip-1\n")
	writeFile(t, filepath.Join(work, "screens", "loading.png"), "png")
	writeFile(t, filepath.Join(work, "screens", "strip-1.png"), "png")
	mainShot := filepath.Join(t.TempDir(), "loading-main.png")
	writeFile(t, mainShot, "png")
	good := `{"demo": {"title": "Long strip on the branch", "caption": "Scrolls into chapter 9."},
 "shots": [
  {"file": "screens/loading.png", "screen": "Loading", "group": "Reader", "side": "branch", "result": "minor-difference", "note": "The shimmer moved.", "caption": "Loading on the branch"},
  {"file": "` + mainShot + `", "screen": "Loading", "group": "Reader", "side": "main", "commit": "65f2c6d"},
  {"file": "screens/strip-1.png", "screen": "Chapter 8 to 9", "group": "Long strip", "step": 1}]}`
	script, err := filepath.Abs(filepath.Join("pilot", "scripts", "register.sh"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(shots string) (string, error) {
		writeFile(t, filepath.Join(work, "shots.json"), shots)
		_ = os.Remove(f.calls)
		cmd := exec.Command("bash", script)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=pilot-1")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(good); err != nil {
		t.Fatalf("register.sh: %v\n%s", err, out)
	}
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	want := []string{
		"proof add " + filepath.Join(work, "demo.mp4") + " --kind video --title Long strip on the branch --caption Scrolls into chapter 9.",
		"proof add " + filepath.Join(work, "screens", "loading.png") + " --kind screenshot --title loading --caption Loading on the branch --meta-json " + filepath.Join(work, "meta", "1.json"),
		"proof add " + mainShot + " --kind screenshot --title loading-main --caption  --meta-json " + filepath.Join(work, "meta", "2.json"),
		"proof add " + filepath.Join(work, "screens", "strip-1.png") + " --kind screenshot --title strip-1 --caption  --meta-json " + filepath.Join(work, "meta", "3.json"),
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("polaris calls:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	for name, wantMeta := range map[string]string{
		"1.json": `{"screen":"Loading","group":"Reader","side":"branch","result":"minor-difference","note":"The shimmer moved."}`,
		"2.json": `{"screen":"Loading","group":"Reader","side":"main","commit":"65f2c6d"}`,
		"3.json": `{"screen":"Chapter 8 to 9","group":"Long strip","step":1}`,
	} {
		out, err := exec.Command("jq", "-c", ".", filepath.Join(work, "meta", name)).Output()
		if err != nil || strings.TrimSpace(string(out)) != wantMeta {
			t.Errorf("meta %s = %s (%v), want %s", name, out, err, wantMeta)
		}
	}

	for _, tt := range []struct{ name, shots, wantErr string }{
		{"no demo caption", strings.Replace(good, `"caption": "Scrolls into chapter 9."`, `"caption": ""`, 1), "demo has no caption"},
		{"side and step", strings.Replace(good, `"step": 1`, `"step": 1, "side": "branch"`, 1), "not both or neither"},
		{"bad result", strings.Replace(good, "minor-difference", "same", 1), `result is "same"`},
		{"shot not listed", strings.Replace(good, `"file": "screens/strip-1.png"`, `"file": "screens/loading.png"`, 1), "lists no shot for: strip-1"},
		{"missing file", strings.Replace(good, mainShot, "/nope.png", 1), "/nope.png not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := run(tt.shots)
			if err == nil || !strings.Contains(out, tt.wantErr) {
				t.Fatalf("register.sh = %v, %q; want a refusal saying %q", err, out, tt.wantErr)
			}
			if data, _ := os.ReadFile(f.calls); strings.Contains(string(data), "proof add") {
				t.Fatalf("a refused shots.json registered proof:\n%s", data)
			}
		})
	}
}

// TestPilotReportCheck runs pilot's check-report.sh on a report in the G4
// shape and on reports that break it: the build and baseline commits, the
// environment, new findings apart from existing ones, each group sorted by
// severity, counts that match, and ids that are not reused.
func TestPilotReportCheck(t *testing.T) {
	head := "# Pilot\n\n## Build\nCommit 1a2b3c4 of the order branch, scheme Reader, signed adhoc.\n\n" +
		"## Environment\niPhone 17 clone of Golden, iOS 26.1, fresh install.\n\n" +
		"## Baseline\nBase 9f8e7d6 (origin/main); every finding was checked there too.\n\n" +
		"## Proof\n- demo: the filter, 18 s\n- screenshot: filter-open\n\n" +
		"## Findings\nNew: 2 (0 high, 1 medium, 1 low). Pre-existing: 1 (0 high, 0 medium, 1 low).\n\n"
	newFindings := "### New\n- **a11y:library.main.populated:FilterButton** medium: the filter button has no label.\n" +
		"- **pilot:filter-flicker** low: the list flickers once on open.\n\n"
	existing := "### Pre-existing\n- **a11y:settings.main:button#1** low: the close button has no label.\n"
	report := head + newFindings + existing
	clean := "## Build\nCommit 1a2b3c4.\n\n## Environment\niPhone 17.\n\n## Baseline\nBase 9f8e7d6.\n\n## Proof\n- demo\n\n" +
		"## Findings\nNew: 0 (0 high, 0 medium, 0 low). Pre-existing: 0 (0 high, 0 medium, 0 low).\n\n### New\nNone.\n\n### Pre-existing\nNone.\n"
	tests := []struct {
		name, report, wantErr string
	}{
		{"complete", report, ""},
		{"no findings", clean, ""},
		{"no build commit", strings.Replace(report, "Commit 1a2b3c4 of", "The tip of", 1), `"## Build" names no commit`},
		{"hex word, not a commit", strings.Replace(report, "Commit 1a2b3c4 of", "The cafebabe build of", 1), `"## Build" names no commit`},
		{"too long for a SHA", strings.Replace(report, "Commit 1a2b3c4", "Commit 1a2b3c4d5e6f1a2b3c4d5e6f1a2b3c4d5e6f1a2b3", 1), `"## Build" names no commit`},
		{"upper-case SHA in a code span", strings.Replace(report, "Commit 1a2b3c4 of", "Built `1A2B3C4D` from", 1), ""},
		{"full SHA after commit", strings.Replace(report, "Commit 1a2b3c4", "commit 1a2b3c4d5e6f1a2b3c4d5e6f1a2b3c4d5e6f1a2b", 1), ""},
		{"no baseline commit", strings.Replace(report, "Base 9f8e7d6 (origin/main)", "origin/main", 1), `"## Baseline" names no commit`},
		{"no environment", strings.Replace(report, "## Environment\niPhone 17 clone of Golden, iOS 26.1, fresh install.\n\n", "", 1), `no "## Environment" section`},
		{"low before medium", strings.Replace(strings.Replace(report, "** medium: the filter", "** low: the filter", 1),
			"** low: the list", "** medium: the list", 1), "not sorted by severity"},
		{"id reused", strings.Replace(report, "pilot:filter-flicker", "a11y:library.main.populated:FilterButton", 1), "used twice"},
		{"counts wrong", strings.Replace(report, "New: 2 (0 high, 1 medium, 1 low)", "New: 2 (0 high, 2 medium, 0 low)", 1), "counts say"},
		{"no counts line", strings.Replace(report, "New: 2 (0 high, 1 medium, 1 low). Pre-existing: 1 (0 high, 0 medium, 1 low).\n", "", 1), "no counts line"},
		{"pre-existing first", head + existing + "\n" + newFindings, `"### Pre-existing" comes before "### New"`},
		{"no pre-existing group", head + newFindings, `no "### Pre-existing" group`},
		{"bad bullet", strings.Replace(report, "- **pilot:filter-flicker** low:", "- pilot:filter-flicker (low):", 1), "not a finding"},
		{"unknown severity", strings.Replace(report, "** low: the list", "** minor: the list", 1), "not a finding"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.md")
			writeFile(t, path, tt.report)
			cmd := exec.Command("sh", filepath.Join("pilot", "scripts", "check-report.sh"), path)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("check-report.sh: %v\n%s", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("check-report.sh = %v, %q; want a failure saying %q", err, stderr.String(), tt.wantErr)
			}
		})
	}
}

// TestPilotContract pins the pilot: a leased simulator through sim.sh,
// exploring in AXe agent mode from returned captures, routes from the
// feature map, a UI change updating the map, the accessibility pass,
// Playwright for web, proof through polaris proof add, and the G4 report.
func TestPilotContract(t *testing.T) {
	want := map[string][]string{
		"pilot/SKILL.md": {
			`"$S/sim.sh" up`, "polaris sim acquire --wait", "Never clone, boot, change or delete simulators yourself",
			"axe describe-ui --agent --view navigation", "--snapshot-id", "Never `sleep` in agent mode",
			"`polaris proof map path <screen>`", "`polaris proof map check`",
			"**Capture only what the change touches.**", "never the whole app", "the project's committed baseline of those screens",
			"Hold the simulator only while you drive it",
			"**A UI change updates the feature map.**", "Never weaken a journey to make it pass",
			"**A map with no start gets one.**", `"start": "<screen id>"`,
			`"$S/a11y.sh" <screen>`, "playwright-cli", "getByRole", "--kind video", "--kind screenshot",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `"$S/check-report.sh" "$R"`, `polaris agent report --summary "$R"`,
			"| `## Build` |", "| `## Environment` |", "| `## Baseline` |", "| `## Proof` |", "| `## Findings` |",
			"`### New`", "`### Pre-existing`", "`axe init --client claude`",
			`polaris job run --name build -- "$S/build.sh"`, "polaris job wait build",
			"**Exit 3 means still queued: run `sim.sh up` again**", "never use a simulator you did not lease",
			"the project's own screen-map or screenshot scripts too",
			`jq -r 'if .flows_tracked then ".polaris/proof/flows" else .flows_dir end'`, "never search the disk for one",
			"**Main beside branch.**", "never one joined image", "one screenshot per frame, never a joined strip",
			"To build another revision, never `git worktree` (Polaris refuses it): `git archive <sha> | tar -x -C \"$POLARIS_SCRATCH/src-<sha>\"`, then build that folder as a job.",
			"`<work dir>/shots.json`", `"side": "main"`, `"step": 1`, "`minor-difference`", "`existing-bug`", "--meta-json",
			`"group": "app"`, `"check": "pass" or "fail"`,
		},
		"pilot/references/axe.md":        {"--agent", "snapshotID", "60 seconds", "`--view full`", "batch --file"},
		"pilot/references/playwright.md": {"playwright-cli open", "video-start", "getByRole", "snapshot", "--filename"},
		"NOTICE.md":                      {"`pilot`: `create-verification-skill` and `maintain-verification-skill`"},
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
	// One lease and one build serve exploring and recording alike.
	if data, err := os.ReadFile("pilot/SKILL.md"); err != nil || strings.Count(string(data), `"$S/sim.sh" up`) != 1 ||
		strings.Count(string(data), `"$S/build.sh"`) != 1 {
		t.Errorf("pilot/SKILL.md runs sim.sh up %d times and build.sh %d times, want once each (%v)",
			strings.Count(string(data), `"$S/sim.sh" up`), strings.Count(string(data), `"$S/build.sh"`), err)
	}
	if data, err := os.ReadFile("gather/SKILL.md"); err == nil && strings.Contains(string(data), "git ls-files") {
		t.Error("gather/SKILL.md still searches for the feature map itself; it reads polaris proof config")
	}
}
