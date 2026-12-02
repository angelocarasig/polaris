package loop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
)

// scheduleThreeTickets plays the scheduler: it reads the backlog and gives
// each ticket an order with one drive stage, as the schedule skill does.
func (w *e2eWorld) scheduleThreeTickets() {
	w.t.Helper()
	scheduler := w.session("the scheduler", func(s *e2eSession) bool { return s.req.Skill == "schedule" })
	next := `{"orders":[
		{"id":"1","title":"Pinch to zoom in the reader","rationale":"Readers zoom panels.","stages":[{"do":"drive"}]},
		{"id":"2","title":"Sort the library by last read","rationale":"Recent first.","stages":[{"do":"drive"}]},
		{"id":"3","title":"Show the login error","rationale":"Errors were swallowed.","stages":[{"do":"drive"}]}
	]}`
	if err := os.WriteFile(filepath.Join(w.layout.State, "orders-next.json"), []byte(next), 0o644); err != nil {
		w.t.Fatal(err)
	}
	scheduler.end("completed")
}

// TestEndToEndDriverPipeline runs ticket 1 through the whole drive
// pipeline with the real loop, git and CLI, the test playing every agent;
// tickets 2 and 3 run beside it, sharing the simulators.
func TestEndToEndDriverPipeline(t *testing.T) {
	w := newE2EWorld(t)
	w.cycle()
	w.scheduleThreeTickets()
	driver := w.driver("1")
	w.driver("2")
	w.driver("3")

	// 1. Gather. The gatherer goes quiet; the driver's watch reports it
	// stalled, and a steer gets it going again.
	gatherer := w.spawn(driver, "--role", "gatherer", "--skill", "gather", "--model", "claude-opus-5-5",
		"--effort", "medium", "--goal", "Map how the reader handles gestures and zoom")
	g := w.agentSession("1", gatherer)
	if g.req.WorktreePath != driver.req.WorktreePath {
		t.Fatalf("gatherer runs in %s, want the order worktree %s", g.req.WorktreePath, driver.req.WorktreePath)
	}
	if dir := g.env("POLARIS_SKILL_DIR"); filepath.Base(dir) != "gather" {
		t.Fatalf("gatherer skill dir = %q", dir)
	}
	var watch struct {
		Stalled []struct {
			ID string `json:"id"`
		} `json:"stalled"`
	}
	if err := json.Unmarshal([]byte(w.run(driver, "agent", "watch", "--min", "1s", "--max", "2s")), &watch); err != nil {
		t.Fatal(err)
	}
	if len(watch.Stalled) != 1 || watch.Stalled[0].ID != gatherer {
		t.Fatalf("watch = %+v, want %s stalled", watch, gatherer)
	}
	w.run(driver, "agent", "steer", gatherer, "You have been quiet: report what you found so far.")
	if got := g.controller.received(); len(got) != 1 || !strings.Contains(got[0], "report what you found") {
		t.Fatalf("gatherer received %q, want the driver's steer", got)
	}
	w.report(g, "# Gather\n\n- Zoom lives in app/reader.go (ZoomLevel).\n")
	w.finish(g)

	// 2. Design review, with its state chart.
	design := w.spawn(driver, "--role", "reviewer", "--skill", "review-design", "--model", "claude-opus-5-5",
		"--effort", "medium", "--id", "design-review", "--goal", "Review the zoom design")
	d := w.agentSession("1", design)
	w.report(d, "# Design review\n\nApprove.\n\n```mermaid\nstateDiagram-v2\n  [*] --> Fit\n  Fit --> Zoomed: pinch\n```\n")
	w.finish(d)

	// 3. The user steers the driver from the issue page: split the work.
	// The driver gets the message and rewrites its plan.
	steer := "Split it in two: the zoom gesture, and a store that keeps the level."
	w.control(ControlCommand{Action: "steer", Target: "1", Prompt: steer})
	if got := driver.controller.received(); len(got) != 1 || got[0] != steer {
		t.Fatalf("driver received %q, want the user's steer", got)
	}
	if events, err := os.ReadFile(filepath.Join(w.layout.State, "sessions", driver.ID(), "events.ndjson")); err != nil || !strings.Contains(string(events), "keeps the level") {
		t.Fatalf("driver events = %q, %v; want the steer in its feed", events, err)
	}
	planPath := agentwatch.PlanPath(w.layout.State, "1")
	writeIn(t, filepath.Dir(planPath), "plan.md",
		"# Plan\n\n1. Gather\n2. Design review\n3. Two pairs: the zoom gesture, the zoom store\n")

	// 4. Two tutor/learn pairs from the rewritten plan, one per unit it
	// names, each briefed with it; each teacher spawns its student on a
	// sub-branch. Both students change the same line, so the second merge
	// conflicts; its student, reopened, merges the order branch and
	// resolves it.
	_, unitList, ok := strings.Cut(readIn(t, filepath.Dir(planPath), "plan.md"), "Two pairs: ")
	units := strings.Split(strings.TrimSpace(unitList), ", ")
	if !ok || len(units) != 2 {
		t.Fatalf("plan.md names units %q, want the steer's two", units)
	}
	var tutors []string
	for _, unit := range units {
		tutor := w.spawn(driver, "--role", "teacher", "--skill", "tutor", "--model", "claude-opus-5-5", "--effort", "medium",
			"--goal", "Teach "+unit, "--input", planPath)
		w.agentSession("1", tutor)
		briefPath := agentwatch.BriefPath(w.layout.State, "1", tutor)
		if brief := readIn(t, filepath.Dir(briefPath), filepath.Base(briefPath)); !strings.Contains(brief, planPath) || !strings.Contains(brief, "Teach "+unit) {
			t.Fatalf("%s's brief = %q, want the plan's unit and plan.md as an input", tutor, brief)
		}
		tutors = append(tutors, tutor)
	}
	var students []string
	for i, tutor := range tutors {
		teacher := w.agentSession("1", tutor)
		student := w.spawn(teacher, "--role", "student", "--skill", "learn", "--model", "claude-haiku-5-5", "--effort", "low",
			"--branch", "sub", "--goal", fmt.Sprintf("Part %d of zoom", i+1))
		if a := w.agent("1", student); a.SpawnedBy != tutor {
			t.Fatalf("%s spawned by %q, want %s", student, a.SpawnedBy, tutor)
		}
		students = append(students, student)
	}
	s1, s2 := w.agentSession("1", students[0]), w.agentSession("1", students[1])
	if s1.req.WorktreePath == driver.req.WorktreePath || s2.req.WorktreePath == s1.req.WorktreePath {
		t.Fatalf("students share a worktree: %s, %s", s1.req.WorktreePath, s2.req.WorktreePath)
	}
	w.commit(s1, "feat: pinch to zoom", map[string]string{
		"app/reader.go":  "package app\n\nfunc ZoomLevel() int { return 2 }\n",
		"app/gesture.go": "package app\n\nfunc Pinch(scale float64) float64 { return scale }\n",
	})
	w.commit(s2, "feat: keep the zoom level", map[string]string{
		"app/reader.go": "package app\n\nfunc ZoomLevel() int { return store.level }\n",
		"app/store.go":  "package app\n\nvar store struct{ level int }\n",
	})
	for _, s := range []*e2eSession{s1, s2} {
		w.report(s, "# Done\n\nCommitted on my branch.\n")
		w.finish(s)
	}
	for _, tutor := range tutors {
		teacher := w.agentSession("1", tutor)
		w.report(teacher, "# Pass\n\nThe student's diff does it.\n")
		w.finish(teacher)
	}

	w.run(driver, "agent", "merge", students[0])
	out, err := w.wait(w.start(driver, "agent", "merge", students[1]))
	if err == nil || !strings.Contains(out, "app/reader.go") {
		t.Fatalf("second merge = %q, %v; want a conflict in app/reader.go", out, err)
	}
	if status := e2eGitStatus(t, driver.req.WorktreePath); status != "" {
		t.Fatalf("order worktree after the conflict = %q, want it clean", status)
	}
	orderBranch := w.loop.canonical.Orders["1"].Delivery.Branch
	w.run(driver, "agent", "steer", students[1], "Your merge conflicts in app/reader.go: merge "+orderBranch+" into your branch, keep both changes, then report.")
	s2 = w.agentSession("1", students[1])
	if !strings.Contains(s2.req.Prompt, "keep both changes") {
		t.Fatalf("reopened student prompt %q, want the driver's steer", s2.req.Prompt)
	}
	if err := exec.Command("git", "-C", s2.req.WorktreePath, "merge", "-q", orderBranch).Run(); err == nil {
		t.Fatal("merging the order branch into the student's: no conflict")
	}
	w.commit(s2, "fix: merge the zoom gesture", map[string]string{
		"app/reader.go": "package app\n\nfunc ZoomLevel() int { return store.level * 2 }\n",
	})
	w.report(s2, "# Resolved\n\nKept the store and the gesture.\n")
	w.finish(s2)
	w.run(driver, "agent", "merge", students[1])
	if got := readIn(t, driver.req.WorktreePath, "app/reader.go"); !strings.Contains(got, "store.level * 2") {
		t.Fatalf("order branch reader.go = %q, want the resolution", got)
	}

	// 5. Audit and code review side by side. Each finds one thing.
	auditor := w.spawn(driver, "--role", "auditor", "--skill", "audit", "--model", "claude-opus-5-5", "--effort", "medium",
		"--goal", "Audit the change")
	codeReview := w.spawn(driver, "--role", "reviewer", "--skill", "review-code", "--model", "claude-opus-5-5",
		"--effort", "medium", "--id", "code-review", "--goal", "Review the code")
	a := w.agentSession("1", auditor)
	w.report(a, "# Audit\n\n## Findings\n\n1. app/gesture.go: Pinch lets the scale go below 1.\n")
	w.finish(a)
	cr := w.agentSession("1", codeReview)
	w.report(cr, "# Code review\n\n## Findings\n\n1. app/store.go: the level starts at 0, so a page opens unzoomed.\n")
	w.finish(cr)

	// The audit's fix round reopens the gesture's pair: the driver steers
	// its teacher, who steers its student back to work on the student's
	// own sub-branch, which the merge brought up to date.
	w.run(driver, "agent", "steer", tutors[0], "The audit found Pinch lets the scale go below 1: have your student clamp it.")
	teacher := w.agentSession("1", tutors[0])
	w.run(teacher, "agent", "steer", students[0], "Clamp Pinch's scale to at least 1, then report.")
	s1 = w.agentSession("1", students[0])
	if !strings.Contains(s1.req.Prompt, "at least 1") {
		t.Fatalf("reopened student prompt %q, want its teacher's steer", s1.req.Prompt)
	}
	if !strings.Contains(readIn(t, s1.req.WorktreePath, "app/reader.go"), "store.level * 2") {
		t.Fatalf("reopened %s works on a stale branch: reader.go = %q, want the order branch's",
			students[0], readIn(t, s1.req.WorktreePath, "app/reader.go"))
	}
	w.commit(s1, "fix: clamp the pinch scale", map[string]string{
		"app/gesture.go": "package app\n\nfunc Pinch(scale float64) float64 { return max(scale, 1) }\n",
	})
	w.report(s1, "# Fixed\n\nPinch clamps to 1.\n")
	w.finish(s1)
	w.report(teacher, "# Pass\n\nThe clamp holds.\n")
	w.finish(teacher)
	w.run(driver, "agent", "merge", students[0])
	w.run(driver, "agent", "steer", auditor, "Check the fix to app/gesture.go.")
	a = w.agentSession("1", auditor)
	w.report(a, "# Audit, round 2\n\nNo findings.\n")
	w.finish(a)

	// The code review's fix round reopens the store's pair too, but its
	// student fails. The driver discards it and briefs a fresh pair with
	// the review and the failed round's report.
	w.run(driver, "agent", "steer", tutors[1], "The code review found the level starts at 0: have your student start it at 1.")
	teacher = w.agentSession("1", tutors[1])
	w.run(teacher, "agent", "steer", students[1], "Start the zoom level at 1, then report.")
	s2 = w.agentSession("1", students[1])
	s2.end("failed")
	w.awaitAgent("1", students[1], state.AgentFailed)
	w.report(teacher, "# Blocked\n\nMy student failed before changing anything.\n")
	w.finish(teacher)
	w.run(driver, "agent", "discard", students[1])
	if a := w.agent("1", students[1]); !a.Discarded {
		t.Fatalf("%s after discard = %+v, want it discarded", students[1], a)
	}
	originalBrief := agentwatch.BriefPath(w.layout.State, "1", tutors[1])
	findings := w.agent("1", codeReview).ReportPath
	failedRound := w.agent("1", tutors[1]).ReportPath
	freshTutor := w.spawn(driver, "--role", "teacher", "--skill", "tutor", "--model", "claude-opus-5-5", "--effort", "medium",
		"--goal", "Start the zoom level at 1", "--input", originalBrief, "--input", findings, "--input", failedRound)
	teacher = w.agentSession("1", freshTutor)
	freshBrief := readIn(t, filepath.Dir(agentwatch.BriefPath(w.layout.State, "1", freshTutor)), "brief.md")
	for _, input := range []string{originalBrief, findings, failedRound} {
		if !strings.Contains(freshBrief, input) {
			t.Fatalf("the fresh teacher's brief lacks the input %s:\n%s", input, freshBrief)
		}
	}
	freshStudent := w.spawn(teacher, "--role", "student", "--skill", "learn", "--model", "claude-haiku-5-5", "--effort", "low",
		"--branch", "sub", "--goal", "Start the zoom level at 1")
	s3 := w.agentSession("1", freshStudent)
	w.commit(s3, "fix: open pages at zoom level 1", map[string]string{
		"app/store.go": "package app\n\nvar store = struct{ level int }{level: 1}\n",
	})
	w.report(s3, "# Done\n\nThe level starts at 1.\n")
	w.finish(s3)
	w.report(teacher, "# Pass\n\nThe store starts at 1.\n")
	w.finish(teacher)
	w.run(driver, "agent", "merge", freshStudent)
	if got := readIn(t, driver.req.WorktreePath, "app/store.go"); !strings.Contains(got, "level: 1") {
		t.Fatalf("order branch store.go = %q, want the fresh pair's fix", got)
	}
	w.run(driver, "agent", "steer", codeReview, "Check the fix to app/store.go.")
	cr = w.agentSession("1", codeReview)
	w.report(cr, "# Code review, round 2\n\nApprove.\n")
	w.finish(cr)

	// 6. Ticket 2's driver meets the cap: MaxLiveAgents live agents, one more is
	// refused until one finishes.
	driver2 := w.driver("2")
	var gatherers []string
	for i := range state.MaxLiveAgents {
		gatherers = append(gatherers, w.spawn(driver2, "--role", "gatherer", "--skill", "gather", "--model", "claude-sonnet-5-5",
			"--goal", fmt.Sprintf("Look at part %d", i+1)))
	}
	out, err = w.wait(w.start(driver2, "agent", "spawn", "--role", "gatherer", "--skill", "gather", "--model", "claude-sonnet-5-5", "--goal", "One more"))
	if err == nil || !strings.Contains(out, fmt.Sprintf("has %d live agents, the most it may run", state.MaxLiveAgents)) {
		t.Fatalf("spawn past the cap = %q, %v; want the cap", out, err)
	}
	first := w.agentSession("2", gatherers[0])
	w.report(first, "# Part 1\n\nNothing to change.\n")
	w.finish(first)
	w.spawn(driver2, "--role", "gatherer", "--skill", "gather", "--model", "claude-sonnet-5-5", "--goal", "One more")

	// 7. Verification: pilot, tester and profiler each need a simulator,
	// as does ticket 3's pilot. Two can run at once; the others wait in
	// line, across tickets, and get one as each is released.
	pilot := w.spawn(driver, "--role", "pilot", "--skill", "pilot", "--model", "claude-opus-5-5", "--effort", "medium",
		"--branch", "sub", "--goal", "Fly the zoom")
	tester := w.spawn(driver, "--role", "tester", "--skill", "test", "--model", "claude-sonnet-5-5", "--effort", "medium",
		"--branch", "sub", "--goal", "Test the zoom")
	profiler := w.spawn(driver, "--role", "profiler", "--skill", "profile", "--model", "claude-sonnet-5-5", "--effort", "medium", "--goal", "Measure the pinch")
	pilot3 := w.spawn(w.driver("3"), "--role", "pilot", "--skill", "pilot", "--model", "claude-opus-5-5", "--branch", "sub", "--goal", "Fly the login error")
	p, ts, pr := w.agentSession("1", pilot), w.agentSession("1", tester), w.agentSession("1", profiler)
	p3 := w.agentSession("3", pilot3)

	acquire := func(s *e2eSession) *e2eCall { return w.start(s, "sim", "acquire", "--wait") }
	pilotSim, testerSim := acquire(p), acquire(ts)
	w.until("two leases held", func() bool { return w.leaseCount(state.SimHeld) == 2 })
	pilot3Sim := acquire(p3)
	w.until("ticket 3's pilot in line", func() bool { return w.leaseCount(state.SimWaiting) == 1 })
	profilerSim := acquire(pr)
	w.until("the profiler in line", func() bool { return w.leaseCount(state.SimWaiting) == 2 })
	// The pilot and the tester ask at once, so either may be first.
	if held := w.leaseHolders(state.SimHeld); !reflect.DeepEqual(slices.Sorted(slices.Values(held)), []string{"1/" + pilot, "1/" + tester}) {
		t.Fatalf("held = %v, want ticket 1's pilot and tester", held)
	}
	if waiting := w.leaseHolders(state.SimWaiting); !reflect.DeepEqual(waiting, []string{"3/" + pilot3, "1/" + profiler}) {
		t.Fatalf("waiting = %v, want ticket 3's pilot first, then the profiler", waiting)
	}
	lease := func(call *e2eCall) string {
		out, err := w.wait(call)
		if err != nil {
			t.Fatalf("sim acquire: %v", err)
		}
		var got struct {
			LeaseID string `json:"lease_id"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil || got.LeaseID == "" {
			t.Fatalf("sim acquire printed %q: %v", out, err)
		}
		return got.LeaseID
	}

	pilotLease := lease(pilotSim)
	w.run(p, "proof", "add", w.scratchFile("zoomed.png", onePixelPNG), "--kind", "screenshot", "--title", "Zoomed to 200%")
	w.run(p, "sim", "release", pilotLease)
	pilot3Lease := lease(pilot3Sim)
	// The first release went to the head of the line, across tickets; the
	// profiler still waits, both simulators taken.
	if held := w.leaseHolders(state.SimHeld); !reflect.DeepEqual(slices.Sorted(slices.Values(held)), []string{"1/" + tester, "3/" + pilot3}) {
		t.Fatalf("held after the pilot's release = %v, want ticket 1's tester and ticket 3's pilot", held)
	}
	if waiting := w.leaseHolders(state.SimWaiting); !reflect.DeepEqual(waiting, []string{"1/" + profiler}) || profilerSim.finished() {
		t.Fatalf("waiting after the pilot's release = %v (acquire returned: %v), want the profiler still in line", waiting, profilerSim.finished())
	}
	// Ticket 3's pilot maps the error and writes its flow, on its
	// sub-branch, before it flies it.
	w.commit(p3, "test: map the login error", map[string]string{
		"Demos/ScreenMap/screens.json": `{"start":"login","screens":[{"id":"login"},{"id":"login.error"}]}` + "\n",
	})
	w.commit(p3, "test: add the login error flow", map[string]string{
		".polaris/proof/flows/login-error.txt": "tap --id sign-in --wait-timeout 5\n# screenshot: error\n",
	})
	w.run(p3, "proof", "add", w.scratchFile("error.png", onePixelPNG), "--kind", "screenshot", "--title", "Login error shown")
	w.run(p3, "sim", "release", pilot3Lease)

	testerLease := lease(testerSim)
	w.commit(ts, "test: cover the pinch clamp", map[string]string{
		"app/gesture_test.go": "package app\n\nimport \"testing\"\n\nfunc TestPinchClamps(t *testing.T) {\n\tif Pinch(0.5) != 1 {\n\t\tt.Fatal(\"want 1\")\n\t}\n}\n",
	})
	w.run(ts, "proof", "add", w.scratchFile("tests.md", "# Tests\n\n12 passed.\n"), "--kind", "tests", "--title", "Tests: 12 passed",
		"--meta-json", w.scratchFile("tests.json", `{"passed":12,"failed":0,"skipped":0,"duration_s":4.2,"coverage_pct":81.5,"failures":[]}`))
	w.run(ts, "sim", "release", testerLease)

	profilerLease := lease(profilerSim)
	w.run(pr, "proof", "add", w.scratchFile("perf.md", "# Pinch\n\nBound by layout.\n"), "--kind", "perf", "--title", "Pinch frame",
		"--meta-json", w.scratchFile("perf.json", `{"base_sha":"`+w.loop.canonical.Orders["1"].Delivery.BaseSHA+`","metrics":[{"name":"pinch frame","unit":"ms","better":"lower","runs":5,"threshold_pct":5,`+
			`"base_runs":[14,14,14,14,14],"head_runs":[9,9,9,9,9],"base":14,"head":9,"base_iqr":[14,14],"head_iqr":[9,9],"base_range":[14,14],"head_range":[9,9]}]}`))
	w.run(pr, "sim", "release", profilerLease)
	w.until("every lease released", func() bool { return w.leaseCount(state.SimHeld)+w.leaseCount(state.SimWaiting) == 0 })

	for _, s := range []*e2eSession{p, ts, pr} {
		w.report(s, "# Verified\n\nProof registered.\n")
		w.finish(s)
	}
	w.run(driver, "agent", "merge", pilot)
	w.run(driver, "agent", "merge", tester)
	if !strings.Contains(readIn(t, driver.req.WorktreePath, "app/gesture_test.go"), "TestPinchClamps") {
		t.Fatal("the tester's test is not on the order branch after its merge")
	}

	// Ticket 3 delivers. Its tester runs before the pilot's flow and map
	// merge; they are the pilot's own commits, so the test results stay
	// current and order ready takes them without a re-test.
	driver3 := w.driver("3")
	tester3 := w.spawn(driver3, "--role", "tester", "--skill", "test", "--model", "claude-sonnet-5-5", "--effort", "medium",
		"--branch", "sub", "--goal", "Test the login error")
	ts3 := w.agentSession("3", tester3)
	w.commit(ts3, "test: cover the login error", map[string]string{
		"app/login_test.go": "package app\n\nimport \"testing\"\n\nfunc TestLoginError(t *testing.T) {}\n",
	})
	w.run(ts3, "proof", "add", w.scratchFile("tests3.md", "# Tests\n\n4 passed.\n"), "--kind", "tests", "--title", "Tests: 4 passed",
		"--meta-json", w.scratchFile("tests3.json", `{"passed":4,"failed":0,"skipped":0,"duration_s":1.2,"coverage_pct":70,"failures":[]}`))
	for _, s := range []*e2eSession{p3, ts3} {
		w.report(s, "# Verified\n\nProof registered.\n")
		w.finish(s)
	}
	w.run(driver3, "agent", "merge", pilot3)
	w.run(driver3, "agent", "merge", tester3)
	proof3, err := w.layout.ProofState("3")
	if err != nil {
		t.Fatal(err)
	}
	manifest3, err := proof.Read(proof3)
	if err != nil {
		t.Fatal(err)
	}
	var tested string
	for _, item := range manifest3.Items {
		if item.Kind == proof.KindTests {
			tested = item.SHA
		}
	}
	if moved := e2eGit(t, driver3.req.WorktreePath, "diff", "--name-only", tested, "HEAD"); moved != ".polaris/proof/flows/login-error.txt\nDemos/ScreenMap/screens.json" {
		t.Fatalf("ticket 3's branch moved %q since its tests ran, want only the pilot's flow and map", moved)
	}
	w.run(driver3, "order", "ready")
	driver3.end("completed")
	w.until("ticket 3's PR", func() bool {
		order := w.loop.canonical.Orders["3"]
		return order.Status == state.OrderInReview && order.Delivery.PRNumber != 0
	})
	w.assertProofCurrent("3", 2)

	// 8. The scribe fixes the docs the change made wrong.
	scribe := w.spawn(driver, "--role", "scribe", "--skill", "scribe", "--model", "claude-sonnet-5-5", "--effort", "medium",
		"--allow-markdown", "--goal", "Fix the docs the zoom change made wrong")
	sc := w.agentSession("1", scribe)
	w.commit(sc, "docs: say the reader zooms", map[string]string{"README.md": "# App\n\nPinch to zoom in the reader.\n"})
	w.report(sc, "# Docs\n\nREADME says the reader zooms.\n")
	w.finish(sc)

	// 9. The chronicler turns the audit's finding into a check, and files
	// the existing occurrences as one cleanup issue the scheduler leaves
	// alone.
	chronicler := w.spawn(driver, "--role", "chronicler", "--skill", "chronicle", "--model", "claude-sonnet-5-5", "--effort", "medium",
		"--goal", "Turn the corrections into checks")
	ch := w.agentSession("1", chronicler)
	w.commit(ch, "chore: ratchet unclamped scales", map[string]string{
		".polaris/config.toml": readIn(t, ch.req.WorktreePath, ".polaris/config.toml") +
			"\n[[enforce.ratchet]]\nname = \"unclamped scale\"\npattern = 'return scale\\b'\nglob = \"*.go\"\n",
	})
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(w.run(ch, "issue", "create", "--title", "Clamp the remaining scales",
		"--description-file", w.scratchFile("cleanup.md", "Every scale should clamp to 1, as Pinch now does.\n"),
		"--label", "polaris", "--backlog", "--wait")), &created); err != nil || created.Key == "" {
		t.Fatalf("issue create: %+v, %v", created, err)
	}
	todos := readIn(t, w.project, ".polaris/todos.md")
	if parked := todos[strings.Index(todos, "## Parked"):]; !strings.Contains(parked, created.Key+". [ ] Clamp the remaining scales #polaris") {
		t.Fatalf("todos.md =\n%s\nwant the cleanup issue %s under ## Parked", todos, created.Key)
	}
	w.report(ch, "# Chronicle\n\n- Ratchet: unclamped scale.\n- Cleanup: "+created.Key+".\n")
	w.finish(ch)

	// 10. The chronicler committed a check after the tests ran, so the
	// test results are stale at the head: order ready says so, and the
	// driver runs a fresh tester on the final head first. The screenshot
	// and perf proof stay current: only a check and config moved.
	out, err = w.wait(w.start(driver, "order", "ready"))
	if err == nil || !strings.Contains(out, "test results") {
		t.Fatalf("order ready before re-testing = %q, %v; want the stale test results named", out, err)
	}
	retest := w.spawn(driver, "--role", "tester", "--skill", "test", "--model", "claude-sonnet-5-5", "--effort", "medium",
		"--branch", "sub", "--goal", "Run the tests on the final head")
	rt := w.agentSession("1", retest)
	retestLease := lease(w.start(rt, "sim", "acquire", "--wait"))
	w.run(rt, "proof", "add", w.scratchFile("tests-final.md", "# Tests\n\n12 passed.\n"), "--kind", "tests", "--title", "Tests: 12 passed",
		"--meta-json", w.scratchFile("tests-final.json", `{"passed":12,"failed":0,"skipped":0,"duration_s":4.1,"coverage_pct":81.5,"failures":[]}`))
	w.run(rt, "sim", "release", retestLease)
	w.report(rt, "# Tests\n\n12 passed on the final head.\n")
	w.finish(rt)

	// 11. Order ready: the driver ends, its stage completes, and the PR
	// is published with the proof, none of it stale at the final head.
	w.run(driver, "order", "ready")
	driver.end("completed")
	w.until("ticket 1's PR", func() bool {
		order := w.loop.canonical.Orders["1"]
		return order.Status == state.OrderInReview && order.Delivery.PRNumber != 0
	})
	order := w.loop.canonical.Orders["1"]
	published := w.gh.prs[order.Delivery.PRNumber]
	if published.HeadRef != orderBranch || published.Draft {
		t.Fatalf("PR = %+v, want a ready PR from %s", published, orderBranch)
	}
	body := w.gh.bodies[order.Delivery.PRNumber]
	for _, want := range []string{"Zoomed to 200%", `<td>Full suite</td><td><img src="https://img.shields.io/badge/12-2ea043" alt="12 passed">`, `| Pinch frame | 14 ms | 9 ms | -36% | <img src="https://img.shields.io/badge/Faster-2ea043" alt="Faster"> |`} {
		if !strings.Contains(body, want) {
			t.Errorf("PR body lacks %q:\n%s", want, body)
		}
	}
	// The screenshot, perf and the re-run tests.
	w.assertProofCurrent("1", 3)
	log := e2eGit(t, driver.req.WorktreePath, "log", "--format=%s", orderBranch)
	for _, want := range []string{"feat: pinch to zoom", "fix: clamp the pinch scale", "test: cover the pinch clamp", "docs: say the reader zooms", "chore: ratchet unclamped scales"} {
		if !strings.Contains(log, want) {
			t.Errorf("order branch log lacks %q:\n%s", want, log)
		}
	}
}

// TestEndToEndThreeTicketsRunConcurrently schedules three tickets and runs
// a driver for each at once, each on its own branch and worktree.
func TestEndToEndThreeTicketsRunConcurrently(t *testing.T) {
	w := newE2EWorld(t)
	w.cycle()
	w.scheduleThreeTickets()
	drivers := []*e2eSession{w.driver("1"), w.driver("2"), w.driver("3")}
	branches := map[string]bool{}
	for _, d := range drivers {
		if d.ended() {
			t.Fatalf("%s ended early", d.who())
		}
		order := w.loop.canonical.Orders[d.env("POLARIS_ORDER_ID")]
		if order.Delivery == nil || order.Delivery.Branch == "" || order.Delivery.Tracker.Key != order.OrderID {
			t.Fatalf("order %s delivery = %+v, want a branch and its ticket", order.OrderID, order.Delivery)
		}
		branches[order.Delivery.Branch] = true
		if _, err := os.Stat(d.req.WorktreePath); err != nil {
			t.Fatalf("%s worktree: %v", d.who(), err)
		}
	}
	if len(branches) != 3 {
		t.Fatalf("branches = %v, want one per ticket", branches)
	}
}
