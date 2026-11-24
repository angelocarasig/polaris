package timeline

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// raw builds a session's raw.ndjson the way the provider streams it.
type raw struct {
	lines []any
	n     int
}

func (r *raw) call(tool string, input map[string]any, start time.Time, output string, done time.Time) string {
	r.n++
	id := "toolu_" + string(rune('a'+r.n))
	r.lines = append(r.lines, map[string]any{"_ts": start, "type": "assistant", "message": map[string]any{
		"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}},
	}})
	if !done.IsZero() {
		r.lines = append(r.lines, map[string]any{"_ts": done, "type": "user", "message": map[string]any{
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": output}},
		}})
	}
	return id
}

func (r *raw) bash(command string, start time.Time, output string, done time.Time) string {
	return r.call("Bash", map[string]any{"command": command}, start, output, done)
}

func (r *raw) progress(id string, when time.Time) {
	r.lines = append(r.lines, map[string]any{"_ts": when, "type": "tool_progress", "tool_use_id": id + "-heartbeat-0", "tool_name": "Bash"})
}

func (r *raw) result(turns int, when time.Time) {
	r.lines = append(r.lines, map[string]any{"_ts": when, "type": "result", "num_turns": turns})
}

func (f fixture) raw(id string, r *raw) {
	f.write("sessions/"+id+"/raw.ndjson", jsonLines(f.t, r.lines...))
}

const (
	teacherUDID = "20D43D75-339D-49F9-A0B0-850C89199DFA"
	recDriver   = "ale-7-1234abcd-20261201-100000-aaaaaa"
)

// buildRecordFixture writes order ALE-7, run before the hooks: a teacher
// drafts source in its folder and makes its own worktree, its student
// tests on the teacher's simulator and logs to /tmp (one of which the hook
// did refuse), accepted totals change without a word, the pilot is cut
// off by the time limit, sleeps through a 40-minute lease and is called
// stalled mid-sleep, the tester's queued request expires, a steer ends the
// driver, a resume runs no turn, and the pilot runs on Opus.
func buildRecordFixture(t *testing.T) string {
	t.Helper()
	f := fixture{t: t, dir: t.TempDir()}
	m, s := time.Minute, time.Second
	draft := filepath.Join(f.dir, "orders/ALE-7/agents/teacher-1/drafts/Zoom.swift")
	f.write("orders/ALE-7/agents/teacher-1/drafts/Zoom.swift", "struct Zoom {}\n")
	f.write("orders/ALE-7/agents/teacher-1/instructions.md", "1. add Zoom\n")
	f.write("orders/ALE-7/agents/student-1/scratch/helper.py", "print(1)\n")

	agent := func(id, role, model string, sessions ...state.AttemptNode) state.AgentNode {
		return state.AgentNode{ID: id, Role: role, Model: model, Status: state.AgentDone, Attempts: sessions}
	}
	attempt := func(id string, start, end time.Duration, status state.AttemptStatus) state.AttemptNode {
		return state.AttemptNode{SessionID: id, Status: status, StartedAt: at(start), CompletedAt: at(end)}
	}
	order := state.OrderNode{
		OrderID: "ALE-7", Title: "zoom", Status: state.OrderActive,
		Stages: []state.StageNode{{
			StageIndex: 0, TaskKey: "drive", Kind: state.StageKindDrive, Status: state.StageRunning,
			Attempts: []state.AttemptNode{attempt(recDriver, 0, 90*m, state.AttemptRunning)},
		}},
		Agents: []state.AgentNode{
			agent("teacher-1", "teacher", "claude-opus-5-5", attempt("teacher-1-s1", m, 20*m, state.AttemptCompleted)),
			agent("student-1", "student", "claude-haiku-5-5",
				attempt("student-1-s1", 5*m, 15*m, state.AttemptFailed), attempt("student-1-s2", 15*m, 15*m+s, state.AttemptCompleted)),
			agent("pilot-1", "pilot", "claude-opus-5-5", attempt("pilot-1-s1", 20*m, 80*m, state.AttemptCompleted)),
			agent("tester-1", "tester", "claude-haiku-5-5", attempt("tester-1-s1", 20*m, 60*m, state.AttemptCompleted)),
			agent("gatherer-1", "gatherer", "claude-opus-5-5", attempt("gatherer-1-s1", m, 4*m, state.AttemptCompleted)),
		},
	}
	snapshot := reducer.DurableSnapshot{State: state.State{Orders: map[string]state.OrderNode{"ALE-7": order}}}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(f.dir, snapshotFile), snapshot); err != nil {
		t.Fatal(err)
	}
	span := func(id string, start, end time.Duration) {
		f.session(id, "claude-haiku-5-5", 0.1, []map[string]any{canon("init", "session started", at(start), 0), canon("result", "turn complete", at(end), 0.1)})
	}

	// The teacher drafts source and makes its own worktree, and learns its
	// clone's UDID from sim acquire.
	span("teacher-1-s1", m, 20*m)
	teacher := &raw{}
	teacher.bash("polaris sim acquire --wait", at(2*m), `{"lease_id":"sim-1","name":"polaris-x-ALE-7-teacher-1","udid":"`+teacherUDID+`"}`, at(2*m+s))
	teacher.call("Write", map[string]any{"file_path": draft, "content": "struct Zoom {}"}, at(3*m), "File created", at(3*m+s))
	teacher.bash("git worktree add --detach /tmp/t1-check HEAD", at(4*m), "Preparing worktree", at(4*m+s))
	f.raw("teacher-1-s1", teacher)

	// The student uses the teacher's simulator and logs to /tmp; the hook
	// refused one write to /tmp... no: it refused one simulator call.
	span("student-1-s1", 5*m, 15*m)
	student := &raw{}
	student.bash("SIM="+teacherUDID+" && xcodebuild test -destination \"id=$SIM\" > /tmp/s1.log", at(6*m), "verify: 120 passed, 0 failed", at(8*m))
	student.bash("xcodebuild test -destination id="+teacherUDID, at(9*m),
		"simulator "+teacherUDID+" refused: it is not leased to you", at(9*m+s))
	student.bash("D=/rt/orders/ALE-7/agents/teacher-1/drafts && cp $D/Zoom.swift Sources/", at(12*m), "", at(12*m+s))
	student.bash("python3 $POLARIS_SCRATCH/helper.py", at(10*m), "Test run with 118 tests in 9 suites passed after 3s\nExecuted 2 tests, with 0 failures\n** TEST SUCCEEDED **", at(11*m))
	f.raw("student-1-s1", student)
	span("student-1-s2", 15*m, 15*m+s)
	empty := &raw{}
	empty.result(0, at(15*m+s))
	f.raw("student-1-s2", empty)

	// The pilot is cut off by the time limit, then sleeps through its lease.
	span("pilot-1-s1", 20*m, 80*m)
	pilot := &raw{}
	pilot.bash("./scripts/capture.sh reader", at(21*m), "Exit code 143\nCommand timed out after 10m 0s", at(31*m))
	pilot.bash("sleep 600; tail -3 log", at(32*m), "ok", at(42*m))
	sleeping := pilot.bash("sleep 590; tail -3 log", at(43*m), "ok", at(52*m+50*s))
	pilot.progress(sleeping, at(51*m+30*s))
	f.raw("pilot-1-s1", pilot)

	span("tester-1-s1", 20*m, 60*m)
	tester := &raw{}
	tester.bash("sleep 30", at(21*m), "", at(21*m+30*s))
	f.raw("tester-1-s1", tester)
	span("gatherer-1-s1", m, 4*m)

	// The driver is steered and its session ends at once; its watch calls
	// the sleeping pilot stalled.
	f.session(recDriver, "claude-opus-5-5", 2, []map[string]any{
		canon("init", "session started", at(0), 0),
		canon("result", "turn complete", at(90*m), 2),
	})
	driver := &raw{}
	driver.bash("polaris agent watch --token abc", at(30*m), "Exit code 1\nError: unknown flag: --token\nUsage:\n  polaris agent watch", at(30*m+s))
	driver.bash("polaris agent watch", at(43*m), `{"stalled":[{"id":"pilot-1","idle_seconds":540}],"waited_seconds":540}`, at(52*m))
	f.raw(recDriver, driver)

	denials, err := filepath.Rel(f.dir, enforce.DenialsPath(f.dir, "ALE-7"))
	if err != nil {
		t.Fatal(err)
	}
	f.write(denials, jsonLines(t, map[string]any{
		"at": at(9 * m), "order_id": "ALE-7", "agent_id": "student-1", "role": "student", "session_id": "student-1-s1",
		"tool": "Bash", "rule": "simulator", "target": teacherUDID, "reason": "not leased to you",
	}))
	f.write(controlAckFile, jsonLines(t,
		map[string]any{"id": "1", "action": "sim-acquire", "status": "ok", "at": at(2 * m), "result": map[string]any{"lease_id": "sim-1", "status": "cloning", "name": "polaris-x-ALE-7-teacher-1"}},
		map[string]any{"id": "2", "action": "sim-release", "status": "ok", "at": at(19 * m), "result": map[string]any{"lease_id": "sim-1"}},
		map[string]any{"id": "3", "action": "sim-acquire", "status": "ok", "at": at(20 * m), "result": map[string]any{"lease_id": "sim-2", "status": "cloning", "name": "polaris-x-ALE-7-pilot-1"}},
		map[string]any{"id": "4", "action": "sim-release", "status": "ok", "at": at(70 * m), "result": map[string]any{"lease_id": "sim-2"}},
		map[string]any{"id": "5", "action": "sim-acquire", "status": "ok", "at": at(21 * m), "result": map[string]any{"lease_id": "sim-3", "status": "waiting", "name": "polaris-x-ALE-7-tester-1"}},
		map[string]any{"id": "6", "action": "sim-release", "status": "ok", "at": at(51 * m), "result": map[string]any{"lease_id": "sim-3"}},
		map[string]any{"id": "7", "action": "steer", "order_id": "ALE-7", "target": "ALE-7", "status": "ok", "at": at(90*m - 2*s)},
	))
	f.write("orders/ALE-7/log.md", "# Log\n\n"+
		"- 2026-12-01T10:16:00Z accept teacher-1 pass: 120 pass/0 fail\n"+
		"- 2026-12-01T10:40:00Z accept tester-1 pass: 100 pass/0 fail\n"+
		"- 2026-12-01T10:50:00Z the total differs: tester runs the other scheme\n"+
		"- 2026-12-01T10:55:00Z accept pilot-1 pass: 104 pass/0 fail\n")
	return f.dir
}

func findingWith(t *testing.T, tl Timeline, section, text string) Finding {
	t.Helper()
	for _, f := range tl.Findings {
		if f.Section == section && strings.Contains(f.Summary+" "+strings.Join(f.Evidence, " "), text) {
			return f
		}
	}
	t.Fatalf("no %s finding with %q in %+v", section, text, tl.Findings)
	return Finding{}
}

// TestBreachesFromTheRecord replays every recorded call through the hook's
// rules: the teacher's drafts and worktree, the student's use of the
// teacher's simulator (one call the hook refused, the rest went through),
// /tmp writes, and the drafts still on disk; a student's helper in its own
// scratch is no breach.
func TestBreachesFromTheRecord(t *testing.T) {
	tl, err := Build(buildRecordFixture(t), "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		who, rule, source string
		refused           bool
	}
	var got []key
	for _, b := range tl.Breaches {
		got = append(got, key{b.Who, b.Rule, b.Source, b.Refused})
	}
	// The draft on disk is dated by its file, after the run.
	want := []key{
		{"teacher-1", enforce.RuleSourceWrite, "replay", false},
		{"teacher-1", enforce.RuleGitWorktree, "replay", false},
		{"student-1", enforce.RuleSimulator, "replay", false},
		{"student-1", enforce.RuleSimulator, "hook", true},
		{"student-1", "copied-from-agent", "replay", false},
		{"teacher-1", "agent-dir-source", "agent-dir", false},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("breaches %+v, want %+v", got, want)
	}
	if b := tl.Breaches[0]; !strings.HasSuffix(b.Target, "drafts/Zoom.swift") || b.Tool != "Write" {
		t.Fatalf("draft breach %+v", b)
	}
	findingWith(t, tl, SectionBreaches, "teacher-1 (teacher): 1 source writes by a role that does not write source went through")
	findingWith(t, tl, SectionBreaches, "student-1 (student): 1 uses of a simulator not leased to it refused by the hook")
	findingWith(t, tl, SectionBreaches, "agents/teacher-1/drafts/Zoom.swift")
	if md := Markdown(tl); !strings.Contains(md, "## Role breaches from the record") || !strings.Contains(md, "**breach-1**") {
		t.Fatalf("markdown lacks breaches:\n%s", md)
	}
}

// TestTmpWritesAreBreaches: a student's log redirected under /tmp is a
// breach of its own (rule tmp); the simulator rule wins on the same call.
func TestTmpWritesAreBreaches(t *testing.T) {
	dir := buildRecordFixture(t)
	f := fixture{t: t, dir: dir}
	tester := &raw{}
	tester.bash("xcodebuild build > /tmp/t1-run.log 2>&1", at(22*time.Minute), "", at(23*time.Minute))
	f.raw("tester-1-s1", tester)
	tl, err := Build(dir, "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	f1 := findingWith(t, tl, SectionBreaches, "tester-1 (tester): 1 writes under the shared /tmp went through")
	if !strings.Contains(strings.Join(f1.Evidence, " "), "/tmp/t1-run.log") {
		t.Fatalf("tmp evidence %v", f1.Evidence)
	}
}

// TestVerificationTotals reads totals from session outputs (verify.sh's
// line, XCTest plus Swift Testing counts) and the log's acceptances, and
// flags only the change the log does not explain.
func TestVerificationTotals(t *testing.T) {
	tl, err := Build(buildRecordFixture(t), "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var session []int
	for _, tot := range tl.Totals {
		if tot.Source == "session" {
			session = append(session, tot.Passed)
		}
	}
	if !slices.Equal(session, []int{120, 120}) {
		t.Fatalf("session totals %v in %+v", session, tl.Totals)
	}
	if len(tl.TotalChanges) != 2 || tl.TotalChanges[0].Explanation != "" || tl.TotalChanges[1].Explanation == "" {
		t.Fatalf("changes %+v", tl.TotalChanges)
	}
	f := findingWith(t, tl, SectionVerification, "120 → 100")
	if f.ID != "verify-1" || strings.Contains(fmtFindings(tl), "100 → 104 (accept pilot-1) with no explanation") {
		t.Fatalf("verification findings %s", fmtFindings(tl))
	}
}

// TestWaiting finds the pilot's call cut off at 10 minutes, its sleeps,
// its 50-minute hold spent mostly asleep, and the tester's queued request
// that ended without a simulator.
func TestWaiting(t *testing.T) {
	tl, err := Build(buildRecordFixture(t), "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Timeouts) != 1 || tl.Timeouts[0].Who != "pilot-1" || tl.Timeouts[0].Seconds != 600 {
		t.Fatalf("timeouts %+v", tl.Timeouts)
	}
	if len(tl.Sleeps) != 1 || tl.Sleeps[0] != (Sleep{Who: "pilot-1", Count: 2, Seconds: 1190, Longest: 600}) {
		t.Fatalf("sleeps %+v", tl.Sleeps)
	}
	if len(tl.Holds) != 1 || tl.Holds[0].Holder != "pilot-1" || tl.Holds[0].Seconds != 3000 || tl.Holds[0].SleepSeconds != 1190 {
		t.Fatalf("holds %+v", tl.Holds)
	}
	findingWith(t, tl, SectionWaiting, "timed out after 10m 0s")
	findingWith(t, tl, SectionWaiting, "tester-1's simulator request sim-3 ended without a simulator after 30m00s queued")
	findingWith(t, tl, SectionWaiting, "pilot-1 held simulator sim-2 for 50m00s")
}

// TestGrantedRequestsAreNotExpired: a request granted while `sim acquire
// --wait` polled, and since released, left no ack saying so and is gone
// from canonical state. The loop's sim-cloned record, or the holder's own
// output showing the lease held, marks it granted.
func TestGrantedRequestsAreNotExpired(t *testing.T) {
	expired := "tester-1's simulator request sim-3 ended without a simulator"
	for name, write := range map[string]func(f fixture){
		"loop record": func(f fixture) {
			f.write("orders/ALE-7/loop.ndjson", jsonLines(f.t, map[string]any{
				"at": at(30 * time.Minute), "kind": "sim-cloned", "level": "INFO", "message": "tester-1's simulator sim-3 cloned",
				"attrs": map[string]string{"holder": "tester-1", "lease": "sim-3", "name": "polaris-x-ALE-7-tester-1", "udid": "U3"},
			}))
		},
		"held output": func(f fixture) {
			tester := &raw{}
			tester.bash("polaris sim acquire --wait", at(22*time.Minute),
				`{"status":"held","lease_id":"sim-3","udid":"U3","name":"polaris-x-ALE-7-tester-1"}`, at(30*time.Minute))
			f.raw("tester-1-s1", tester)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := buildRecordFixture(t)
			write(fixture{t: t, dir: dir})
			tl, err := Build(dir, "ALE-7", config.EnforceConfig{})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range tl.Findings {
				if strings.Contains(f.Summary, expired) {
					t.Fatalf("granted request reported expired: %+v", f)
				}
			}
			for _, l := range tl.Leases {
				if l.LeaseID == "sim-3" && (l.EndedWithoutGrant || l.GrantedAt.IsZero()) {
					t.Fatalf("sim-3 = %+v, want granted", l)
				}
			}
		})
	}
}

// TestBuildOutputIsNotADraft keeps derived data, products and result
// bundles in a teacher's scratch out of the agent-folder rule: they are
// what verify.sh builds, not code the teacher wrote.
func TestBuildOutputIsNotADraft(t *testing.T) {
	dir := buildRecordFixture(t)
	f := fixture{t: t, dir: dir}
	for _, rel := range []string{
		"scratch/verify/dd/Build/Products/Debug-iphonesimulator/include/absl/ascii.h",
		"scratch/verify/results.xcresult/Data/x.swift",
		"scratch/pkgs/SourcePackages/checkouts/Kingfisher/Sources/KF.swift",
	} {
		f.write("orders/ALE-7/agents/teacher-1/"+rel, "x\n")
	}
	tl, err := Build(dir, "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range tl.Breaches {
		if b.Rule == "agent-dir-source" && strings.Contains(b.Target, "scratch/") {
			t.Fatalf("build output flagged as a draft: %+v", b)
		}
	}
	// The real draft in drafts/ is still found.
	findingWith(t, tl, SectionBreaches, "drafts/Zoom.swift")
}

// TestInterruptionsAndStalls: the steer that ended the driver, the resume
// that ran no turn, the false stall of the sleeping pilot, and the
// pilot on Opus.
func TestInterruptionsAndStalls(t *testing.T) {
	tl, err := Build(buildRecordFixture(t), "ALE-7", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	findingWith(t, tl, SectionRuns, "driver: session ended 2s after a steer")
	findingWith(t, tl, SectionRuns, "student-1: retry ran no turn")
	findingWith(t, tl, SectionRuns, "driver: polaris command failed: `polaris agent watch --token abc`: Error: unknown flag: --token")
	findingWith(t, tl, SectionBreaches, "student-1 (student): 1 copies out of another agent's folder")
	if len(tl.Stalls) != 1 || tl.Stalls[0].Agent != "pilot-1" || tl.Stalls[0].RunningSeconds != 540 || !tl.Stalls[0].Heartbeat {
		t.Fatalf("stalls %+v", tl.Stalls)
	}
	findingWith(t, tl, SectionStalls, "called pilot-1 stalled")
	findingWith(t, tl, SectionModels, "pilot-1 (pilot) ran on claude-opus-5-5, above its role's default claude-sonnet-5-5")
	for _, f := range tl.Findings {
		// Opus is both roles' default.
		if f.Section == SectionModels && (strings.Contains(f.Summary, "teacher-1") || strings.Contains(f.Summary, "gatherer-1")) {
			t.Fatalf("flagged a role on its own default model: %+v", f)
		}
	}
	// IDs are unique and the JSON names every list.
	seen := map[string]bool{}
	for _, f := range tl.Findings {
		if seen[f.ID] {
			t.Fatalf("duplicate finding id %s", f.ID)
		}
		seen[f.ID] = true
	}
	data, err := json.Marshal(tl)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"breaches":`, `"verification_totals":`, `"total_changes":`, `"timeouts":`, `"sleeps":`, `"long_holds":`, `"interruptions":`, `"false_stalls":`, `"findings":`, `"ended_without_grant":`} {
		if !strings.Contains(string(data), field) {
			t.Fatalf("json lacks %s", field)
		}
	}
}

func fmtFindings(tl Timeline) string {
	var b strings.Builder
	for _, f := range tl.Findings {
		b.WriteString(f.ID + " " + f.Summary + "\n")
	}
	return b.String()
}
