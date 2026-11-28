package timeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// waitPattern is an action that waits rather than works: an agent watch,
// a job wait, a blocking simulator acquire, a sleep.
var waitPattern = regexp.MustCompile(`polaris\s+(agent\s+watch|job\s+wait|sim\s+acquire)|(^|[\s;&|(])sleep\s+[0-9]`)

// verifyPattern is an action that runs the order's verification: its
// verify.sh, or a test run.
var verifyPattern = regexp.MustCompile(`verify\.sh|xcodebuild\s[^|;]*\btest\b|test-without-building|\bgo\s+test\b|\bpnpm\s+(run\s+)?(check|test)\b|\bnpm\s+test\b|\bswift\s+test\b`)

// runsVerification reports whether a canonical action is a shell command
// that runs verification: the match must come before any heredoc, whose
// text only mentions it.
func runsVerification(message string) bool {
	if !strings.HasPrefix(message, "$ ") {
		return false
	}
	loc := verifyPattern.FindStringIndex(message)
	if loc == nil {
		return false
	}
	heredoc := strings.Index(message, "<<")
	return heredoc < 0 || loc[0] < heredoc
}

// steerMatchWindow is how close a session's record of a steer must be to
// the loop's ack of it to be the same steer.
const steerMatchWindow = 10 * time.Second

// span is one session's time, for the gaps and what was in flight.
type span struct {
	holder     string
	start, end time.Time
	lines      []canonicalLine
}

type builder struct {
	runtimeDir string
	cfg        config.EnforceConfig
	order      state.OrderNode
	t          Timeline
	spans      []span
	activity   []time.Time
	acks       []controlAck
	// recorded are the sessions whose raw record was read; simAcks every
	// simulator ack of the project and simLeases canonical state's
	// leases, for the leases each call ran under.
	recorded  []recorded
	simAcks   []controlAck
	simLeases []state.SimLease
	// cloned is when each lease the loop recorded as cloned got its
	// simulator, by lease ID.
	cloned map[string]time.Time
}

// sessionCaller is who a session ran as: an agent's ID and role, or a
// stage's task and index with role driver for the drive stage.
type sessionCaller struct {
	agentID, role, taskKey string
	stage                  int
}

// Build reads the order's account from runtimeDir, judging recorded tool
// calls by the enforcement hook's rules under cfg. It fails only when the
// order is not in canonical state; anything else missing is left out.
func Build(runtimeDir, orderID string, cfg config.EnforceConfig) (Timeline, error) {
	snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, snapshotFile))
	if err != nil {
		return Timeline{}, err
	}
	order, ok := snapshot.State.Orders[orderID]
	if !ok {
		return Timeline{}, fmt.Errorf("order %s not found in canonical state", orderID)
	}
	b := &builder{runtimeDir: runtimeDir, cfg: cfg, order: order, simLeases: snapshot.State.Simulators.Leases}
	b.t = Timeline{
		OrderID: order.OrderID, Title: order.Title, Status: string(order.Status),
		CostByRole: []RoleCost{}, Agents: []Agent{}, Stages: []Stage{}, Failures: []Failure{}, Steers: []Steer{},
		Restarts: []Restart{}, Gaps: []Gap{}, Leases: []Lease{}, Denials: []Denial{}, Verification: []Run{},
		Effects: []EffectFailure{}, Warnings: []Warning{}, LoopEvents: []LoopEvent{},
		Breaches: []Breach{}, Totals: []Total{}, TotalChanges: []TotalChange{}, Timeouts: []Timeout{}, Sleeps: []Sleep{},
		Holds: []Hold{}, Interruptions: []Interruption{}, Stalls: []Stall{}, Findings: []Finding{},
	}
	if d := order.Delivery; d != nil {
		b.t.Branch, b.t.BaseSHA, b.t.HeadSHA, b.t.PR = d.Branch, d.BaseSHA, d.HeadSHA, d.PRNumber
	}
	b.readAcks()
	b.stages()
	b.agents()
	b.steers()
	// The loop's records say which leases were granted, so they come first.
	b.loopRecords()
	b.leases(snapshot.State.Simulators)
	b.effects(snapshot.EffectLedger)
	b.loopEvents()
	b.denials()
	logLines := readLog(agentwatch.LogPath(runtimeDir, orderID))
	b.t.LogLines = len(logLines)
	for _, l := range logLines {
		b.activity = append(b.activity, l.At)
	}
	b.window()
	b.gaps()
	b.costByRole()
	b.fromRecord()
	b.sortLists()
	b.findings()
	return b.t, nil
}

// readAcks keeps the control acks about this order.
func (b *builder) readAcks() {
	leases := map[string]bool{}
	scanLines(filepath.Join(b.runtimeDir, controlAckFile), func(line []byte) {
		var ack controlAck
		if json.Unmarshal(line, &ack) != nil {
			return
		}
		var result ackResult
		_ = json.Unmarshal(ack.Result, &result)
		if strings.HasPrefix(ack.Action, "sim-") && ack.Status == "ok" {
			b.simAcks = append(b.simAcks, ack)
		}
		// A release names only its lease, which an earlier acquire named.
		ours := ack.OrderID == b.order.OrderID || result.OrderID == b.order.OrderID ||
			strings.HasPrefix(ack.Action, "sim-") && strings.Contains(result.Name, "-"+b.order.OrderID+"-") ||
			ack.Action == "sim-release" && leases[result.LeaseID]
		if !ours {
			return
		}
		if ack.Action == "sim-acquire" && result.LeaseID != "" {
			leases[result.LeaseID] = true
		}
		ack.At = ack.At.UTC()
		b.acks = append(b.acks, ack)
		if ack.Action != "agent-watched" {
			b.activity = append(b.activity, ack.At)
		}
		if ack.Status == "error" {
			who := firstNonEmpty(ack.AgentID, ack.Target, result.AgentID, ack.Caller, "driver")
			b.t.Failures = append(b.t.Failures, Failure{At: ack.At, Who: who, What: ack.Action + " refused: " + ack.Message})
		}
	})
}

// session builds one session from its attempt and directory, recording
// its span, activity, denials and verification runs under holder.
func (b *builder) session(a state.AttemptNode, kind, holder, model string, who sessionCaller) Session {
	files := readSession(b.runtimeDir, a.SessionID)
	s := Session{
		SessionID: a.SessionID, Kind: kind, Status: string(a.Status), Model: firstNonEmpty(files.meta.Model, model),
		Error: a.Error, Reason: a.Reason, Recorded: files.found, Events: len(files.canonical),
	}
	s.Start = a.StartedAt.UTC()
	if len(files.canonical) > 0 && (s.Start.IsZero() || files.canonical[0].Timestamp.Before(s.Start)) {
		s.Start = files.canonical[0].Timestamp.UTC()
	}
	s.End = s.Start
	if n := len(files.canonical); n > 0 && files.canonical[n-1].Timestamp.After(s.End) {
		s.End = files.canonical[n-1].Timestamp.UTC()
	}
	if done := a.CompletedAt.UTC(); !done.IsZero() && done.After(s.End) && a.Status != state.AttemptRunning {
		s.End = done
	}
	s.WallSeconds = seconds(s.End.Sub(s.Start))
	active, idle := activeIdle(files.canonical, s.Start, s.End)
	s.ActiveSeconds, s.IdleSeconds = seconds(active), seconds(idle)
	s.CostUSD = files.meta.TotalCostUSD
	for _, c := range files.canonical {
		if c.CostUSD > s.CostUSD {
			s.CostUSD = c.CostUSD
		}
		b.activity = append(b.activity, c.Timestamp.UTC())
		if c.Type == "action" && runsVerification(c.Message) {
			b.t.Verification = append(b.t.Verification, Run{At: c.Timestamp.UTC(), Who: holder, Command: clip(strings.TrimPrefix(c.Message, "$ "), 200)})
		}
	}
	if !s.Start.IsZero() {
		b.spans = append(b.spans, span{holder: holder, start: s.Start, end: s.End, lines: files.canonical})
	}
	if files.found {
		b.recorded = append(b.recorded, recorded{
			holder: holder, sessionID: a.SessionID, kind: kind, end: s.End,
			who: b.replayCaller(a.SessionID, who.agentID, who.role, who.taskKey, who.stage),
			raw: readRaw(b.runtimeDir, a.SessionID),
		})
	}
	for _, e := range files.events {
		b.sessionEvent(e, holder, a.SessionID)
	}
	if a.Status == state.AttemptFailed || a.Status == state.AttemptCancelled {
		what := string(a.Status)
		if detail := firstNonEmpty(a.Error, a.Reason); detail != "" {
			what += ": " + detail
		}
		b.t.Failures = append(b.t.Failures, Failure{At: s.End, Who: holder, SessionID: a.SessionID, What: what})
		if strings.Contains(strings.ToLower(a.Error+" "+a.Reason), "restart") {
			b.t.Restarts = append(b.t.Restarts, Restart{At: s.End, Holder: holder, SessionID: a.SessionID, What: firstNonEmpty(a.Error, a.Reason)})
		}
	}
	return s
}

// denials reads the tool calls the enforcement hooks refused for the order,
// from the order's enforce.ndjson.
func (b *builder) denials() {
	records, err := enforce.ReadDenials(b.runtimeDir, b.order.OrderID)
	if err != nil {
		return
	}
	for _, d := range records {
		b.t.Denials = append(b.t.Denials, Denial{
			At: d.At.UTC(), Who: firstNonEmpty(d.AgentID, d.TaskKey, d.Role), SessionID: d.SessionID,
			Tool: d.Tool, Rule: d.Rule, Target: d.Target, Reason: clip(d.Reason, 300),
		})
		b.activity = append(b.activity, d.At.UTC())
	}
}

// sessionEvent picks steers out of a session's events.
func (b *builder) sessionEvent(e sessionEvent, holder, sessionID string) {
	var payload map[string]any
	_ = json.Unmarshal(e.Payload, &payload)
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := payload[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	if e.Type == "action" && str("tool") == "user" {
		b.t.Steers = append(b.t.Steers, Steer{At: e.Timestamp.UTC(), Target: holder, Message: clip(str("summary"), 300), Outcome: "steered"})
	}
}

// stages reads the pipeline's stages and their sessions.
func (b *builder) stages() {
	for i, st := range b.order.Stages {
		stage := Stage{Index: i, TaskKey: st.TaskKey, Kind: string(st.Kind), Status: string(st.Status), Attempts: []Session{}}
		holder := stageHolder(st, i)
		who := sessionCaller{taskKey: st.TaskKey, stage: i}
		if holder == "driver" {
			who.role = "driver"
		}
		for _, a := range st.Attempts {
			if a.SessionID == "" {
				continue
			}
			stage.Attempts = append(stage.Attempts, b.session(a, "first", holder, st.Model, who))
		}
		for j := 1; j < len(stage.Attempts); j++ {
			stage.Attempts[j].Kind = "retry"
		}
		stage.Attempts = append(b.earlierRuns(st, holder, who), stage.Attempts...)
		b.t.Stages = append(b.t.Stages, stage)
	}
}

// stageSessionPattern is a stage session's ID: a prefix naming the order,
// then when it started and a random suffix.
var stageSessionPattern = regexp.MustCompile(`^(.+-)\d{8}-\d{6}-[0-9a-f]+$`)

// earlierRuns finds the stage's sessions canonical state no longer lists:
// a requeued order starts its stage again, dropping the attempts of the
// run that failed. They share the stage's session ID prefix.
func (b *builder) earlierRuns(st state.StageNode, holder string, who sessionCaller) []Session {
	known := map[string]bool{}
	prefixes := map[string]bool{}
	for _, a := range st.Attempts {
		known[a.SessionID] = true
		if m := stageSessionPattern.FindStringSubmatch(a.SessionID); m != nil {
			prefixes[m[1]] = true
		}
	}
	if len(prefixes) == 0 {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(b.runtimeDir, sessionsDir))
	if err != nil {
		return nil
	}
	var runs []Session
	for _, e := range entries {
		id := e.Name()
		m := stageSessionPattern.FindStringSubmatch(id)
		if !e.IsDir() || known[id] || m == nil || !prefixes[m[1]] {
			continue
		}
		files := readSession(b.runtimeDir, id)
		status := files.meta.Status
		if status == "exited" {
			status = "ended"
		}
		s := b.session(state.AttemptNode{SessionID: id, Status: state.AttemptStatus(firstNonEmpty(status, "ended"))}, "earlier run", holder, st.Model, who)
		runs = append(runs, s)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Start.Before(runs[j].Start) })
	return runs
}

func stageHolder(st state.StageNode, i int) string {
	if st.Kind == state.StageKindDrive || st.TaskKey == "drive" {
		return "driver"
	}
	return fmt.Sprintf("stage %d (%s)", i, st.TaskKey)
}

func stageRole(st state.StageNode) string {
	if st.Kind == state.StageKindDrive || st.TaskKey == "drive" {
		return "driver"
	}
	return "stage:" + st.TaskKey
}

// agents reads the order's agents and their sessions.
func (b *builder) agents() {
	for _, a := range b.order.Agents {
		agent := Agent{
			ID: a.ID, Role: a.Role, Model: a.Model, Effort: a.Effort, Status: string(a.Status), SpawnedBy: a.SpawnedBy,
			Branch: a.Branch, Discarded: a.Discarded, ReportPath: a.ReportPath, RequestedAt: a.RequestedAt.UTC(),
			Attempts: []Session{},
		}
		if a.ReportPath != "" {
			_, err := os.Stat(a.ReportPath)
			agent.Report = err == nil
		}
		for i, at := range a.Attempts {
			kind := "first"
			if i > 0 {
				kind = attemptKind(a.Attempts[i-1])
			}
			switch kind {
			case "resume":
				agent.Resumes++
			case "reopen":
				agent.Reopens++
			case "retry":
				agent.Retries++
			}
			s := b.session(at, kind, a.ID, a.Model, sessionCaller{agentID: a.ID, role: a.Role})
			agent.Attempts = append(agent.Attempts, s)
			agent.CostUSD += s.CostUSD
			agent.ActiveSeconds += s.ActiveSeconds
			if agent.Start.IsZero() || s.Start.Before(agent.Start) {
				agent.Start = s.Start
			}
			if s.End.After(agent.End) {
				agent.End = s.End
			}
		}
		agent.Sessions = len(agent.Attempts)
		agent.WallSeconds = seconds(agent.End.Sub(agent.Start))
		agent.IdleSeconds = max(agent.WallSeconds-agent.ActiveSeconds, 0)
		agent.Ended = agentEnded(a, agent.Report)
		b.t.Agents = append(b.t.Agents, agent)
	}
}

// attemptKind is why the session after prev started.
func attemptKind(prev state.AttemptNode) string {
	switch {
	case strings.Contains(prev.Error, "without a report"):
		return "resume"
	case prev.Status == state.AttemptCompleted:
		return "reopen"
	default:
		return "retry"
	}
}

// agentEnded says how the agent stands: its status, whether it reported,
// and why its last session ended when that was not cleanly.
func agentEnded(a state.AgentNode, report bool) string {
	parts := []string{string(a.Status)}
	if a.Discarded {
		parts = append(parts, "discarded")
	}
	if a.ReportPath == "" {
		parts = append(parts, "no report")
	} else if report {
		parts = append(parts, "reported")
	} else {
		parts = append(parts, "report missing on disk")
	}
	ended := strings.Join(parts, ", ")
	if n := len(a.Attempts); n > 0 && !a.Status.IsLive() {
		if detail := firstNonEmpty(a.Attempts[n-1].Error, a.Attempts[n-1].Reason); detail != "" {
			ended += ": " + detail
		}
	}
	return ended
}

// steers adds the loop's acks of steers and reopens, matching each with
// the session's record of its message, and keeps the session records no
// ack matched.
func (b *builder) steers() {
	fromSessions := b.t.Steers
	b.t.Steers = []Steer{}
	used := make([]bool, len(fromSessions))
	for _, ack := range b.acks {
		if ack.Action != "agent-steer" && ack.Action != "steer" {
			continue
		}
		target := firstNonEmpty(ack.AgentID, ack.Target, "driver")
		if ack.Action == "steer" {
			target = "driver"
		}
		steer := Steer{At: ack.At, Target: target, By: firstNonEmpty(ack.Caller, "driver"), Outcome: "steered"}
		if ack.Status == "error" {
			steer.Outcome = "refused: " + ack.Message
		} else if ack.Action == "agent-steer" && !b.runningAt(target, ack.At) {
			steer.Outcome = "reopened"
		}
		for i, s := range fromSessions {
			if !used[i] && s.Target == target && !s.At.Before(ack.At.Add(-steerMatchWindow)) && !s.At.After(ack.At.Add(steerMatchWindow)) {
				used[i], steer.Message = true, s.Message
				break
			}
		}
		b.t.Steers = append(b.t.Steers, steer)
	}
	for i, s := range fromSessions {
		if !used[i] {
			b.t.Steers = append(b.t.Steers, s)
		}
	}
}

// runningAt reports whether holder had a session open at t.
func (b *builder) runningAt(holder string, t time.Time) bool {
	for _, s := range b.spans {
		if s.holder == holder && !t.Before(s.start) && !t.After(s.end) {
			return true
		}
	}
	return false
}

// leases reads the order's simulator leases: those canonical state still
// holds, and those the acks record being acquired and released.
func (b *builder) leases(pool state.SimulatorPool) {
	byID := map[string]*Lease{}
	// fromState are the leases canonical state holds, whose status is
	// current; the acks' is the last they answered.
	fromState := map[string]bool{}
	get := func(id string) *Lease {
		if l, ok := byID[id]; ok {
			return l
		}
		l := &Lease{LeaseID: id}
		byID[id] = l
		return l
	}
	for _, l := range pool.Leases {
		if l.OrderID != b.order.OrderID {
			continue
		}
		lease := get(l.LeaseID)
		fromState[l.LeaseID] = true
		lease.Holder, lease.Status = l.Holder(), string(l.Status)
		lease.RequestedAt, lease.GrantedAt = l.RequestedAt.UTC(), l.GrantedAt.UTC()
	}
	for _, ack := range b.acks {
		if ack.Status != "ok" || !strings.HasPrefix(ack.Action, "sim-") {
			continue
		}
		var result ackResult
		if json.Unmarshal(ack.Result, &result) != nil || result.LeaseID == "" {
			continue
		}
		lease := get(result.LeaseID)
		switch ack.Action {
		case "sim-acquire":
			if lease.RequestedAt.IsZero() || ack.At.Before(lease.RequestedAt) {
				lease.RequestedAt = ack.At
			}
			if (result.Status == "cloning" || result.Status == "held") && (lease.GrantedAt.IsZero() || ack.At.Before(lease.GrantedAt)) {
				lease.GrantedAt = ack.At
			}
			if !fromState[result.LeaseID] {
				lease.Status = result.Status
			}
			if lease.Holder == "" {
				lease.Holder = firstNonEmpty(ack.AgentID, holderFromCloneName(result.Name, b.order.OrderID))
			}
		case "sim-release":
			lease.ReleasedAt = ack.At
			if !fromState[result.LeaseID] {
				lease.Status = "released"
			}
		}
	}
	for _, l := range byID {
		if l.GrantedAt.Year() <= 1 {
			l.GrantedAt = time.Time{}
		}
		if at, ok := b.cloned[l.LeaseID]; ok && l.GrantedAt.IsZero() {
			l.GrantedAt = at
		}
		// A request canonical state no longer holds, or one that failed,
		// ended without a simulator when it was never granted.
		l.EndedWithoutGrant = l.GrantedAt.IsZero() && (!fromState[l.LeaseID] || l.Status == string(state.SimFailed))
		b.t.Leases = append(b.t.Leases, *l)
	}
}

// holderFromCloneName reads the holder from a clone's name,
// polaris-<project>-<order>-<holder>.
func holderFromCloneName(name, orderID string) string {
	if i := strings.Index(name, "-"+orderID+"-"); i >= 0 {
		return name[i+len(orderID)+2:]
	}
	return ""
}

// effects keeps the order's effects that failed.
func (b *builder) effects(ledger []reducer.EffectLedgerRecord) {
	for _, r := range ledger {
		var payload struct {
			OrderID string `json:"order_id"`
		}
		if json.Unmarshal(r.Effect.Payload, &payload) != nil || payload.OrderID != b.order.OrderID {
			continue
		}
		failed := r.Status == reducer.EffectLedgerFailed || r.Result != nil && r.Result.Status == reducer.EffectResultFailed
		if !failed {
			continue
		}
		e := EffectFailure{EffectID: r.EffectID, Type: string(r.Effect.Type), Status: string(r.Status), Attempts: r.Attempts, At: r.LastAttemptAt.UTC()}
		if r.Result != nil {
			e.Error = r.Result.Error
			if !r.Result.Timestamp.IsZero() {
				e.At = r.Result.Timestamp.UTC()
			}
		}
		b.t.Effects = append(b.t.Effects, e)
	}
}

// loopRecords reads the order's loop.ndjson: warnings, and sessions
// reattached after a restart.
func (b *builder) loopRecords() {
	scanLines(agentwatch.LoopRecordPath(b.runtimeDir, b.order.OrderID), func(line []byte) {
		var rec agentwatch.LoopRecord
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		at := rec.At.UTC()
		if rec.Kind == agentwatch.LoopRecordCleanedUp {
			// After the order ended, so not part of its run.
			b.t.LoopEvents = append(b.t.LoopEvents, LoopEvent{At: at, Type: rec.Kind, Detail: rec.Message})
			return
		}
		b.activity = append(b.activity, at)
		switch rec.Kind {
		case agentwatch.LoopRecordReattached:
			b.t.Restarts = append(b.t.Restarts, Restart{At: at, Holder: rec.Attrs["holder"], SessionID: rec.Attrs["session"], What: "reattached after a restart of polaris"})
		case agentwatch.LoopRecordSimCloned:
			if b.cloned == nil {
				b.cloned = map[string]time.Time{}
			}
			b.cloned[rec.Attrs["lease"]] = at
		default:
			attrs := rec.Attrs
			if attrs == nil {
				attrs = map[string]string{}
			}
			b.t.Warnings = append(b.t.Warnings, Warning{At: at, Level: rec.Level, Message: rec.Message, Attrs: attrs})
		}
	})
}

// loopEvents keeps the loop's lifecycle events naming the order.
func (b *builder) loopEvents() {
	scanLines(filepath.Join(b.runtimeDir, loopEventsFile), func(line []byte) {
		var e loopEvent
		if json.Unmarshal(line, &e) != nil {
			return
		}
		var payload struct {
			OrderID string `json:"order_id"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Payload, &payload) != nil || payload.OrderID != b.order.OrderID {
			return
		}
		b.t.LoopEvents = append(b.t.LoopEvents, LoopEvent{At: e.At.UTC(), Type: e.Type, Detail: firstNonEmpty(payload.Reason, payload.Message)})
		b.activity = append(b.activity, e.At.UTC())
	})
}

// window sets the order's start and end from everything recorded.
func (b *builder) window() {
	times := append([]time.Time{}, b.activity...)
	for _, s := range b.spans {
		times = append(times, s.start, s.end)
	}
	for _, t := range times {
		if t.IsZero() {
			continue
		}
		if b.t.Start.IsZero() || t.Before(b.t.Start) {
			b.t.Start = t
		}
		if t.After(b.t.End) {
			b.t.End = t
		}
	}
	b.t.WallSeconds = seconds(b.t.End.Sub(b.t.Start))
	for i := range b.t.Leases {
		l := &b.t.Leases[i]
		switch {
		case l.RequestedAt.IsZero():
		case !l.GrantedAt.IsZero():
			l.WaitSeconds = seconds(l.GrantedAt.Sub(l.RequestedAt))
		case !l.ReleasedAt.IsZero():
			l.WaitSeconds = seconds(l.ReleasedAt.Sub(l.RequestedAt))
		case l.Status == "waiting" && b.t.End.After(l.RequestedAt):
			l.WaitSeconds = seconds(b.t.End.Sub(l.RequestedAt))
		}
	}
}

// gaps finds the stretches of at least GapThreshold with no activity, and
// what was open across each.
func (b *builder) gaps() {
	times := make([]time.Time, 0, len(b.activity))
	for _, t := range b.activity {
		if !t.IsZero() {
			times = append(times, t)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	for i := 1; i < len(times); i++ {
		start, end := times[i-1], times[i]
		if end.Sub(start) < GapThreshold {
			continue
		}
		gap := Gap{Start: start, End: end, Seconds: seconds(end.Sub(start)), InFlight: []string{}}
		for _, s := range b.spans {
			if s.start.After(start) || s.end.Before(end) {
				continue
			}
			last := "started"
			for _, l := range s.lines {
				if l.Timestamp.After(start) {
					break
				}
				last = l.Type
				if l.Message != "" {
					last = clip(l.Message, 120)
				}
			}
			gap.InFlight = append(gap.InFlight, s.holder+": "+last)
		}
		if len(gap.InFlight) == 0 {
			gap.InFlight = append(gap.InFlight, "nothing running")
		}
		b.t.Gaps = append(b.t.Gaps, gap)
	}
}

// costByRole sums cost and time by role, the driver and stages included.
func (b *builder) costByRole() {
	byRole := map[string]*RoleCost{}
	get := func(role string) *RoleCost {
		if r, ok := byRole[role]; ok {
			return r
		}
		r := &RoleCost{Role: role}
		byRole[role] = r
		return r
	}
	for _, a := range b.t.Agents {
		r := get(a.Role)
		r.Agents++
		r.Sessions += a.Sessions
		r.CostUSD += a.CostUSD
		r.ActiveSeconds += a.ActiveSeconds
		r.IdleSeconds += a.IdleSeconds
	}
	for i, st := range b.t.Stages {
		r := get(stageRole(b.order.Stages[i]))
		for _, s := range st.Attempts {
			r.Sessions++
			r.CostUSD += s.CostUSD
			r.ActiveSeconds += s.ActiveSeconds
			r.IdleSeconds += s.IdleSeconds
		}
	}
	for _, r := range byRole {
		if r.Sessions == 0 && r.Agents == 0 {
			continue
		}
		b.t.CostUSD += r.CostUSD
		b.t.CostByRole = append(b.t.CostByRole, *r)
	}
	sort.Slice(b.t.CostByRole, func(i, j int) bool {
		if b.t.CostByRole[i].CostUSD != b.t.CostByRole[j].CostUSD {
			return b.t.CostByRole[i].CostUSD > b.t.CostByRole[j].CostUSD
		}
		return b.t.CostByRole[i].Role < b.t.CostByRole[j].Role
	})
}

// sortLists puts every list in time order, so the output is stable.
func (b *builder) sortLists() {
	sort.SliceStable(b.t.Failures, func(i, j int) bool { return b.t.Failures[i].At.Before(b.t.Failures[j].At) })
	sort.SliceStable(b.t.Steers, func(i, j int) bool { return b.t.Steers[i].At.Before(b.t.Steers[j].At) })
	sort.SliceStable(b.t.Restarts, func(i, j int) bool { return b.t.Restarts[i].At.Before(b.t.Restarts[j].At) })
	sort.SliceStable(b.t.Denials, func(i, j int) bool { return b.t.Denials[i].At.Before(b.t.Denials[j].At) })
	sort.SliceStable(b.t.Verification, func(i, j int) bool { return b.t.Verification[i].At.Before(b.t.Verification[j].At) })
	sort.SliceStable(b.t.Effects, func(i, j int) bool { return b.t.Effects[i].At.Before(b.t.Effects[j].At) })
	sort.SliceStable(b.t.Warnings, func(i, j int) bool { return b.t.Warnings[i].At.Before(b.t.Warnings[j].At) })
	sort.SliceStable(b.t.LoopEvents, func(i, j int) bool { return b.t.LoopEvents[i].At.Before(b.t.LoopEvents[j].At) })
	b.sortRecordLists()
	sort.SliceStable(b.t.Leases, func(i, j int) bool {
		if !b.t.Leases[i].RequestedAt.Equal(b.t.Leases[j].RequestedAt) {
			return b.t.Leases[i].RequestedAt.Before(b.t.Leases[j].RequestedAt)
		}
		return b.t.Leases[i].LeaseID < b.t.Leases[j].LeaseID
	})
}

// activeIdle splits a session's time between working and waiting: the
// time after an action that waits (waitPattern) or after a turn ends is
// waiting, the rest working.
func activeIdle(lines []canonicalLine, start, end time.Time) (active, idle time.Duration) {
	prev, waiting := start, false
	add := func(to time.Time) {
		if !to.After(prev) {
			return
		}
		if waiting {
			idle += to.Sub(prev)
		} else {
			active += to.Sub(prev)
		}
		prev = to
	}
	for _, l := range lines {
		if l.Timestamp.Before(start) || l.Timestamp.After(end) {
			continue
		}
		add(l.Timestamp)
		waiting = l.Type == "result" || l.Type == "action" && waitPattern.MatchString(l.Message)
	}
	add(end)
	return active, idle
}

func seconds(d time.Duration) int {
	if d < 0 {
		return 0
	}
	return int(d.Round(time.Second) / time.Second)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
