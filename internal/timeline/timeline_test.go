package timeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// t0 is when the fixture order's driver starts.
var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

type fixture struct {
	t   *testing.T
	dir string
}

func (f fixture) write(rel, content string) {
	f.t.Helper()
	path := filepath.Join(f.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func jsonLines(t *testing.T, values ...any) string {
	t.Helper()
	var b strings.Builder
	for _, v := range values {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

// canon is a canonical.ndjson line.
func canon(typ, message string, when time.Time, cost float64) map[string]any {
	line := map[string]any{"provider": "claude", "type": typ, "message": message, "timestamp": when}
	if cost > 0 {
		line["cost_usd"] = cost
	}
	return line
}

// session writes a session directory: meta.json, canonical.ndjson and, when
// given, events.ndjson.
func (f fixture) session(id, model string, cost float64, canonical []map[string]any, events ...map[string]any) {
	f.write("sessions/"+id+"/meta.json", fmt.Sprintf(`{"session_id":%q,"status":"exited","model":%q,"total_cost_usd":%v}`, id, model, cost))
	lines := make([]any, len(canonical))
	for i, c := range canonical {
		lines[i] = c
	}
	f.write("sessions/"+id+"/canonical.ndjson", jsonLines(f.t, lines...))
	if len(events) > 0 {
		evs := make([]any, len(events))
		for i, e := range events {
			evs[i] = e
		}
		f.write("sessions/"+id+"/events.ndjson", jsonLines(f.t, evs...))
	}
}

const (
	driverSession  = "ale-9-1234abcd-20261201-100000-aaaaaa"
	earlierSession = "ale-9-1234abcd-20261201-095000-bbbbbb"
)

// buildFixture writes a runtime directory for order ALE-9 with something
// for every section of the timeline: an earlier driver run and a requeue,
// a resumed student, a gatherer stopped by a restart and denied an edit,
// steers, a refused discard, a lease that waited, a failed effect, a
// reattach, a warning, and fourteen idle minutes while the driver
// watched.
func buildFixture(t *testing.T) string {
	t.Helper()
	f := fixture{t: t, dir: t.TempDir()}
	m := time.Minute
	report := filepath.Join(agentwatch.AgentDir(f.dir, "ALE-9", "student-1"), "report.md")
	f.write("orders/ALE-9/agents/student-1/report.md", "done\n")

	order := state.OrderNode{
		OrderID: "ALE-9", Title: "zoom on spreads", Status: state.OrderActive, CreatedAt: at(-10 * m),
		Delivery: &state.OrderDeliveryNode{Branch: "ale-9-zoom", BaseSHA: "aaaaaaaa1111", HeadSHA: "bbbbbbbb2222"},
		Stages: []state.StageNode{{
			StageIndex: 0, TaskKey: "drive", Kind: state.StageKindDrive, Status: state.StageRunning, Model: "claude-opus-5-5",
			Attempts: []state.AttemptNode{{AttemptID: "ALE-9-0-attempt-0", SessionID: driverSession, Status: state.AttemptRunning, StartedAt: at(0)}},
		}},
		Agents: []state.AgentNode{
			{
				ID: "student-1", Role: "student", Model: "claude-haiku-5-5", Effort: "low", Status: state.AgentDone, ReportPath: report,
				Branch: "ale-9-zoom--student-1", RequestedAt: at(m),
				Attempts: []state.AttemptNode{
					{SessionID: "student-1-s1", Status: state.AttemptFailed, StartedAt: at(m), CompletedAt: at(4 * m), Error: "exited without a report"},
					{SessionID: "student-1-s2", Status: state.AttemptCompleted, StartedAt: at(4 * m), CompletedAt: at(6 * m)},
				},
			},
			{
				ID: "gatherer-1", Role: "gatherer", Model: "claude-sonnet-5-5", Status: state.AgentStopped, Branch: "ale-9-zoom", RequestedAt: at(m),
				Attempts: []state.AttemptNode{
					{SessionID: "gatherer-1-s1", Status: state.AttemptCancelled, StartedAt: at(m), CompletedAt: at(3 * m), Reason: "a restart of polaris ended the agent's session"},
				},
			},
		},
	}
	snapshot := reducer.DurableSnapshot{
		State: state.State{
			Orders: map[string]state.OrderNode{"ALE-9": order},
			Simulators: state.SimulatorPool{Capacity: 2, Leases: []state.SimLease{
				{LeaseID: "sim-8", OrderID: "ALE-9", AgentID: "tester-1", Status: state.SimWaiting, RequestedAt: at(25 * m)},
				{LeaseID: "sim-9", OrderID: "ALE-10", AgentID: "pilot-1", Status: state.SimHeld, RequestedAt: at(m), GrantedAt: at(m)},
			}},
		},
		EffectLedger: []reducer.EffectLedgerRecord{
			{EffectID: "event-5-effect-0", Effect: reducer.Effect{Type: "agent_spawn", Payload: json.RawMessage(`{"order_id":"ALE-9","agent_id":"teacher-1"}`)},
				Status: reducer.EffectLedgerFailed, Attempts: 3, Result: &reducer.EffectResult{Status: reducer.EffectResultFailed, Error: "worktree busy", Timestamp: at(26 * m)}},
			{EffectID: "event-6-effect-0", Effect: reducer.Effect{Type: "dispatch", Payload: json.RawMessage(`{"order_id":"ALE-9"}`)}, Status: reducer.EffectLedgerDone},
		},
	}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(f.dir, snapshotFile), snapshot); err != nil {
		t.Fatal(err)
	}

	f.session(earlierSession, "claude-opus-5-5", 0.5, []map[string]any{
		canon("init", "session started", at(-10*m), 0),
		canon("result", "turn complete", at(-8*m), 0.5),
	})
	f.session(driverSession, "claude-opus-5-5", 3, []map[string]any{
		canon("init", "session started", at(0), 0),
		canon("action", "$ polaris agent spawn --role student", at(m), 0),
		canon("action", "$ polaris agent watch", at(2*m), 0),
		canon("action", "$ polaris agent steer student-1 'fix the zoom'", at(20*m), 0),
		canon("action", "$ cat > notes.md <<'EOF'\nrun ./verify.sh later\nEOF", at(20*m+30*time.Second), 0),
		canon("action", "$ ./verify.sh", at(21*m), 0),
		canon("result", "turn complete", at(30*m), 3),
	}, map[string]any{"type": "action", "payload": map[string]any{"tool": "user", "summary": "eta?"}, "timestamp": at(5 * m)})
	f.session("student-1-s1", "claude-haiku-5-5", 0.1, []map[string]any{
		canon("init", "session started", at(m), 0),
		canon("action", "$ ls", at(2*m), 0),
		canon("result", "turn complete", at(4*m), 0.1),
	})
	f.session("student-1-s2", "claude-haiku-5-5", 0.2, []map[string]any{
		canon("init", "session started", at(4*m), 0),
		canon("action", "$ polaris sim acquire --wait", at(4*m+30*time.Second), 0),
		canon("action", "$ xcodebuild test -scheme Zoom", at(5*m+30*time.Second), 0),
		canon("result", "turn complete", at(6*m), 0.2),
	})
	f.session("gatherer-1-s1", "claude-sonnet-5-5", 0, []map[string]any{
		canon("init", "session started", at(m), 0),
		canon("action", "$ rg zoom", at(3*m), 0),
	})
	denials, err := filepath.Rel(f.dir, enforce.DenialsPath(f.dir, "ALE-9"))
	if err != nil {
		t.Fatal(err)
	}
	f.write(denials, jsonLines(t, map[string]any{
		"at": at(2 * m), "order_id": "ALE-9", "agent_id": "gatherer-1", "role": "gatherer",
		"session_id": "gatherer-1-s1", "tool": "Edit", "rule": "source-write", "target": "Zoom.swift",
		"reason": "gatherers do not edit source",
	}))

	f.write(controlAckFile, jsonLines(t,
		map[string]any{"id": "1", "action": "sim-acquire", "status": "ok", "at": at(4*m + 30*time.Second), "result": map[string]any{"lease_id": "sim-7", "status": "waiting", "name": "polaris-x-ALE-9-student-1"}},
		map[string]any{"id": "2", "action": "sim-acquire", "status": "ok", "at": at(5*m + 20*time.Second), "result": map[string]any{"lease_id": "sim-7", "status": "held", "name": "polaris-x-ALE-9-student-1"}},
		map[string]any{"id": "3", "action": "sim-release", "status": "ok", "at": at(6 * m), "result": map[string]any{"lease_id": "sim-7"}},
		map[string]any{"id": "4", "action": "steer", "order_id": "ALE-9", "target": "ALE-9", "status": "ok", "at": at(5*m + 2*time.Second)},
		map[string]any{"id": "5", "action": "agent-steer", "order_id": "ALE-9", "agent_id": "student-1", "status": "ok", "at": at(20 * m)},
		map[string]any{"id": "6", "action": "agent-discard", "order_id": "ALE-9", "agent_id": "gatherer-1", "status": "error", "message": "agent gatherer-1 works on the order branch", "at": at(21 * m)},
		map[string]any{"id": "7", "action": "agent-steer", "order_id": "ALE-10", "agent_id": "x", "status": "ok", "at": at(22 * m)},
	))
	f.write("orders/ALE-9/loop.ndjson", jsonLines(t,
		agentwatch.LoopRecord{At: at(25 * m), Kind: agentwatch.LoopRecordReattached, Level: "INFO", Message: "driver's session reattached", Attrs: map[string]string{"holder": "driver", "session": driverSession}},
		agentwatch.LoopRecord{At: at(26 * m), Kind: agentwatch.LoopRecordWarning, Level: "WARN", Message: "agent start failed", Attrs: map[string]string{"agent": "teacher-1", "error": "worktree busy"}},
		// After the order's run: shown, but not part of its window.
		agentwatch.LoopRecord{At: at(90 * m), Kind: agentwatch.LoopRecordCleanedUp, Level: "INFO", Message: "cleaned up the done order: removed worktree ale-9"},
	))
	f.write(loopEventsFile, jsonLines(t,
		map[string]any{"seq": 1, "type": "stage.failed", "at": at(-8 * m), "payload": map[string]any{"order_id": "ALE-9", "reason": "driver ended without order ready"}},
		map[string]any{"seq": 2, "type": "order.requeued", "at": at(-30 * time.Second), "payload": map[string]any{"order_id": "ALE-9"}},
		map[string]any{"seq": 3, "type": "order.failed", "at": at(m), "payload": map[string]any{"order_id": "ALE-10"}},
	))
	f.write("orders/ALE-9/log.md", "# Log\n\n- 2026-12-01T10:00:30Z goal: zoom on spreads\n- 2026-12-01T10:21:00Z accept student-1\nnot a log line\n")
	return f.dir
}

func TestTimelineOfAFixtureOrder(t *testing.T) {
	dir := buildFixture(t)
	tl, err := Build(dir, "ALE-9", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if tl.Start != at(-10*time.Minute) || tl.End != at(30*time.Minute) || tl.Branch != "ale-9-zoom" || tl.LogLines != 2 {
		t.Fatalf("window %v to %v, branch %q, log lines %d", tl.Start, tl.End, tl.Branch, tl.LogLines)
	}
	if got := fmt.Sprintf("%.2f", tl.CostUSD); got != "3.80" {
		t.Errorf("cost = %s, want 3.80 (driver 3 + earlier run 0.5 + student 0.3)", got)
	}

	student, gatherer := tl.Agents[0], tl.Agents[1]
	if student.Sessions != 2 || student.Resumes != 1 || student.Attempts[1].Kind != "resume" || !student.Report {
		t.Errorf("student = %+v, want 2 sessions, 1 resume, reported", student)
	}
	if student.ActiveSeconds != 240 || student.IdleSeconds != 60 || fmt.Sprintf("%.2f", student.CostUSD) != "0.30" {
		t.Errorf("student active %ds idle %ds cost %.2f, want 240s, 60s (the lease wait), $0.30", student.ActiveSeconds, student.IdleSeconds, student.CostUSD)
	}
	if !strings.Contains(gatherer.Ended, "stopped") || !strings.Contains(gatherer.Ended, "no report") || !strings.Contains(gatherer.Ended, "restart") {
		t.Errorf("gatherer ended = %q", gatherer.Ended)
	}

	driver := tl.Stages[0]
	if len(driver.Attempts) != 2 || driver.Attempts[0].Kind != "earlier run" || driver.Attempts[0].SessionID != earlierSession {
		t.Errorf("drive stage attempts = %+v, want the earlier run first", driver.Attempts)
	}

	if len(tl.Gaps) != 2 || tl.Gaps[1].Start != at(6*time.Minute) || tl.Gaps[1].End != at(20*time.Minute) ||
		!strings.Contains(strings.Join(tl.Gaps[1].InFlight, ";"), "driver: $ polaris agent watch") {
		t.Errorf("gaps = %+v, want the requeue gap and 6m-20m with the driver watching", tl.Gaps)
	}
	if tl.Gaps[0].InFlight[0] != "nothing running" {
		t.Errorf("requeue gap in flight = %v, want nothing running", tl.Gaps[0].InFlight)
	}

	wantFailures := []string{"gatherer-1: cancelled: a restart", "student-1: failed: exited without a report", "gatherer-1: agent-discard refused"}
	failures := ""
	for _, f := range tl.Failures {
		failures += f.Who + ": " + f.What + "\n"
	}
	for _, want := range wantFailures {
		if !strings.Contains(failures, want) {
			t.Errorf("failures:\n%s\nwant one with %q", failures, want)
		}
	}

	if len(tl.Steers) != 2 || tl.Steers[0].Target != "driver" || tl.Steers[0].Message != "eta?" || tl.Steers[1].Outcome != "reopened" {
		t.Errorf("steers = %+v, want the driver's eta? matched to its ack, then student-1 reopened", tl.Steers)
	}
	if len(tl.Restarts) != 2 {
		t.Errorf("restarts = %+v, want the gatherer's and the driver's reattach", tl.Restarts)
	}
	if len(tl.Leases) != 2 || tl.Leases[0].LeaseID != "sim-7" || tl.Leases[0].WaitSeconds != 50 || tl.Leases[0].Holder != "student-1" ||
		tl.Leases[1].LeaseID != "sim-8" || tl.Leases[1].WaitSeconds != 300 {
		t.Errorf("leases = %+v, want sim-7 waited 50s and sim-8 still waiting 5m", tl.Leases)
	}
	if len(tl.Denials) != 1 || tl.Denials[0].Who != "gatherer-1" || tl.Denials[0].Tool != "Edit" {
		t.Errorf("denials = %+v", tl.Denials)
	}
	if len(tl.Verification) != 2 || tl.Verification[0].Who != "student-1" || tl.Verification[1].Command != "./verify.sh" {
		t.Errorf("verification = %+v, want the student's test run and the driver's verify.sh, not the heredoc", tl.Verification)
	}
	if len(tl.Effects) != 1 || tl.Effects[0].Error != "worktree busy" {
		t.Errorf("effects = %+v", tl.Effects)
	}
	if len(tl.Warnings) != 1 || tl.Warnings[0].Attrs["agent"] != "teacher-1" {
		t.Errorf("warnings = %+v", tl.Warnings)
	}
	if len(tl.LoopEvents) != 3 || tl.LoopEvents[0].Type != "stage.failed" || tl.LoopEvents[2].Type != agentwatch.LoopRecordCleanedUp {
		t.Errorf("loop events = %+v, want ALE-9's two and its cleanup", tl.LoopEvents)
	}
	roles := map[string]bool{}
	for _, r := range tl.CostByRole {
		roles[r.Role] = true
	}
	if !roles["driver"] || !roles["student"] || !roles["gatherer"] {
		t.Errorf("cost by role = %+v", tl.CostByRole)
	}

	md := Markdown(tl)
	for _, want := range []string{
		"# Timeline of ALE-9: zoom on spreads", "## Cost by role", "| student-1 | student | claude-haiku-5-5 (low) | 2 (1 resumed) |",
		"## Gaps over 5m00s with no activity", "10:06:00 to 10:20:00 (14m00s): driver: $ polaris agent watch",
		"driver → student-1: reopened", "## Simulator leases", "sim-7 student-1 (released)", "waited 50s",
		"gatherer-1: Edit denied (source-write, Zoom.swift): gatherers do not edit source", "reattached after a restart", "agent start failed (agent=teacher-1",
		"agent_spawn event-5-effect-0", "earlier run " + earlierSession,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}

	data, err := json.Marshal(tl)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"agents":`, `"gaps":`, `"steers":`, `"restarts":`, `"leases":`, `"denials":`, `"verification":`, `"effect_failures":`, `"warnings":`, `"loop_events":`, `"cost_by_role":`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("JSON lacks %s", key)
		}
	}
}

// TestTimelineOfAnUnknownOrder names the order it could not find, and an
// order with nothing recorded prints every section empty.
func TestTimelineOfAnUnknownOrder(t *testing.T) {
	dir := buildFixture(t)
	if _, err := Build(dir, "ALE-404", config.EnforceConfig{}); err == nil || !strings.Contains(err.Error(), "ALE-404") {
		t.Fatalf("unknown order: %v", err)
	}
	snapshot := reducer.DurableSnapshot{State: state.State{Orders: map[string]state.OrderNode{"ALE-1": {OrderID: "ALE-1", Status: state.OrderPending}}}}
	empty := t.TempDir()
	if err := reducer.WriteSnapshotAtomic(filepath.Join(empty, snapshotFile), snapshot); err != nil {
		t.Fatal(err)
	}
	tl, err := Build(empty, "ALE-1", config.EnforceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if md := Markdown(tl); strings.Count(md, "None recorded.") != 19 {
		t.Fatalf("empty order markdown:\n%s", md)
	}
	data, _ := json.Marshal(tl)
	if strings.Contains(string(data), "null") {
		t.Fatalf("empty order JSON has nulls: %s", data)
	}
}
