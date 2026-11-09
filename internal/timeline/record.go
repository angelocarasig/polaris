package timeline

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/state"
)

// LongHold is the shortest simulator lease the timeline reports as a long
// hold.
const LongHold = 30 * time.Minute

// steerEndWindow is how soon after a steer a session's end counts as the
// steer ending it.
const steerEndWindow = 10 * time.Second

// recorded is one session whose raw record the timeline reads, with the
// caller the hook would have seen.
type recorded struct {
	holder, sessionID, kind string
	who                     enforce.Caller
	raw                     rawSession
	end                     time.Time
}

// replayCaller is who the hook would have seen in a session: an agent's ID
// and role, the driver, or a stage without a role, with its scratch
// directory as the session's paths name it.
func (b *builder) replayCaller(sessionID, agentID, role, taskKey string, stageIndex int) enforce.Caller {
	recordedDir := recordedRuntimeDir(b.runtimeDir, sessionID)
	who := enforce.Caller{OrderID: b.order.OrderID, AgentID: agentID, Role: role, TaskKey: taskKey}
	if agentID != "" {
		who.Scratch = filepath.Join(agentwatch.AgentDir(recordedDir, b.order.OrderID, agentID), "scratch")
	} else {
		who.Scratch = filepath.Join(agentwatch.OrderDir(recordedDir, b.order.OrderID), "stages", strconv.Itoa(stageIndex), "scratch")
	}
	return who
}

// fromRecord reads every recorded session's tool calls: breaches, totals,
// timeouts, sleeps, holds, interruptions and false stalls.
func (b *builder) fromRecord() {
	b.grantsFromOutputs()
	history := b.leaseHistory()
	for _, r := range b.recorded {
		for _, c := range r.raw.calls {
			b.replay(r, c, history)
			b.copiedFromAgent(r, c)
			b.totalsFrom(r, c)
			b.timeoutFrom(r, c)
			b.polarisFailure(r, c)
		}
		if r.kind != "first" && r.raw.results > 0 && r.raw.turns == 0 {
			b.t.Interruptions = append(b.t.Interruptions, Interruption{At: r.end, Who: r.holder, SessionID: r.sessionID, What: r.kind + " ran no turn: it ended without reaching its prompt"})
		}
	}
	b.mergeDenials()
	b.agentDirSources()
	b.logTotals()
	b.sleeps()
	b.holds()
	b.steerEnds()
	b.falseStalls()
}

// heldLeasePattern is `polaris sim acquire --wait`'s answer once a lease
// holds its simulator, in either key order.
var heldLeasePattern = regexp.MustCompile(`"status":\s*"held"[^}]*?"lease_id":\s*"([^"]+)"|"lease_id":\s*"([^"]+)"[^}]*?"status":\s*"held"`)

// grantsFromOutputs marks granted the leases a session's output shows
// held. A released lease leaves canonical state, and a request granted
// while `sim acquire --wait` polled has no ack saying so; without this a
// granted request would read as one that ended without a simulator.
func (b *builder) grantsFromOutputs() {
	held := map[string]time.Time{}
	for _, r := range b.recorded {
		for _, c := range r.raw.calls {
			for _, m := range heldLeasePattern.FindAllStringSubmatch(c.Output, -1) {
				id := firstNonEmpty(m[1], m[2])
				if at, ok := held[id]; !ok || c.At.Before(at) {
					held[id] = c.At
				}
			}
		}
	}
	for i := range b.t.Leases {
		l := &b.t.Leases[i]
		if at, ok := held[l.LeaseID]; ok && l.GrantedAt.IsZero() {
			l.GrantedAt = at
			l.EndedWithoutGrant = false
		}
	}
}

// replay judges one recorded call by the hook's rules and the /tmp rule.
func (b *builder) replay(r recorded, c rawCall, history leaseHistory) {
	breach := Breach{At: c.At, Who: r.holder, Role: r.who.Role, SessionID: r.sessionID, Tool: c.Tool, Command: clip(c.Command, 300), Source: "replay"}
	refusedByHook := strings.Contains(c.Output, " refused: ")
	if refusal, ok := enforce.Replay(b.cfg, r.who, c.Tool, r.raw.cwd, c.Input, history.at(c.At)); ok && history.judges(refusal) {
		breach.Rule, breach.Target, breach.Refused = refusal.Rule, refusal.Target, refusedByHook
		b.t.Breaches = append(b.t.Breaches, breach)
		return
	}
	target := ""
	switch c.Tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		if inTmp(c.Path) {
			target = c.Path
		}
	case "Bash":
		target = enforce.BashWrites(c.Command, inTmp)
		if target == "" {
			if m := tmpMkdirPattern.FindStringSubmatch(c.Command); m != nil {
				target = m[1]
			}
		}
	}
	if target != "" {
		breach.Rule, breach.Target = "tmp", target
		b.t.Breaches = append(b.t.Breaches, breach)
	}
}

// copyPattern is a command that copies files.
var copyPattern = regexp.MustCompile(`(?:^|[\s;&|(])(cp|rsync|ditto|install)\s`)

// copiedFromAgent finds an agent copying files out of another agent's
// folder, such as a student copying its teacher's drafts in: the work was
// the other agent's.
func (b *builder) copiedFromAgent(r recorded, c rawCall) {
	if c.Tool != "Bash" || !copyPattern.MatchString(c.Command) {
		return
	}
	marker := "/orders/" + b.order.OrderID + "/agents/"
	for rest := c.Command; ; {
		i := strings.Index(rest, marker)
		if i < 0 {
			return
		}
		rest = rest[i+len(marker):]
		other, _, _ := strings.Cut(rest, "/")
		if other != "" && other != r.who.AgentID && b.isAgent(other) {
			b.t.Breaches = append(b.t.Breaches, Breach{
				At: c.At, Who: r.holder, Role: r.who.Role, SessionID: r.sessionID, Tool: c.Tool,
				Rule: "copied-from-agent", Target: "agents/" + other, Command: clip(c.Command, 300), Source: "replay",
			})
			return
		}
	}
}

func (b *builder) isAgent(id string) bool {
	for _, a := range b.order.Agents {
		if a.ID == id {
			return true
		}
	}
	return false
}

// polarisFailure records a polaris command that failed: a flag it does
// not have, a refusal, a usage error.
func (b *builder) polarisFailure(r recorded, c rawCall) {
	// A pipe such as `| tail -3` hides the exit code, so the output says
	// it failed: cobra's errors, or an ack with status error.
	if c.Tool != "Bash" || !polarisCommandPattern.MatchString(c.Command) {
		return
	}
	loc := polarisErrorPattern.FindStringIndex(c.Output)
	if loc == nil {
		return
	}
	what, _, _ := strings.Cut(c.Output[loc[0]:], "\n")
	if strings.HasPrefix(what, `"status":"error"`) {
		if i := strings.Index(c.Output, `"message":"`); i >= 0 {
			what, _, _ = strings.Cut(c.Output[i+len(`"message":"`):], `"`)
		}
	}
	b.t.Failures = append(b.t.Failures, Failure{At: c.At, Who: r.holder, SessionID: r.sessionID,
		What: "polaris command failed: `" + backticks(clip(c.Command, 120)) + "`: " + clip(what, 160)})
}

// polarisCommandPattern is a command that runs polaris.
var polarisCommandPattern = regexp.MustCompile(`(?:^|[\s;&|(])polaris\s+[a-z]`)

// polarisErrorPattern is how a polaris command says it failed.
var polarisErrorPattern = regexp.MustCompile(`unknown (?:flag|shorthand flag|command)[^\n]*|"status":"error"|(?m)^Error: [^\n]*`)

// tmpMkdirPattern is a directory made, or a build put, under /tmp.
var tmpMkdirPattern = regexp.MustCompile(`(?:\bmkdir\s+(?:-p\s+)?|-(?:derivedDataPath|resultBundlePath)\s+['"]?)((?:/private)?/tmp/[^\s'";|&]+)`)

// inTmp reports whether path is under the shared /tmp, outside any
// session's own directory.
func inTmp(path string) bool {
	p := strings.Trim(strings.TrimSpace(path), `'"`)
	return strings.HasPrefix(p, "/tmp/") || strings.HasPrefix(p, "/private/tmp/")
}

// mergeDenials adds the hook's recorded denials as refused breaches,
// dropping a replayed call that is the same refusal.
func (b *builder) mergeDenials() {
	for _, d := range b.t.Denials {
		matched := false
		for i := range b.t.Breaches {
			r := &b.t.Breaches[i]
			if r.Source == "replay" && r.Rule == d.Rule && (r.SessionID == d.SessionID || r.Who == d.Who) &&
				r.At.Sub(d.At).Abs() <= steerMatchWindow {
				r.Refused, r.Source, matched = true, "hook", true
				break
			}
		}
		if !matched {
			b.t.Breaches = append(b.t.Breaches, Breach{
				At: d.At, Who: d.Who, SessionID: d.SessionID, Tool: d.Tool, Rule: d.Rule, Target: d.Target, Refused: true, Source: "hook",
			})
		}
	}
}

// buildOutputDirs are directories a build writes: derived data, products,
// package checkouts, result bundles. Headers and sources in them are build
// output, not code an agent drafted.
var buildOutputDirs = map[string]bool{
	"dd": true, "DerivedData": true, "Build": true, "SourcePackages": true, ".build": true,
	"node_modules": true, "checkouts": true,
}

func isBuildOutput(name string) bool {
	return buildOutputDirs[name] || strings.HasSuffix(name, ".xcresult") || strings.HasSuffix(name, ".xcarchive")
}

// agentDirSources lists source files in each agent's folder outside its
// scratch directory, and for a teacher anywhere in it: drafts a student
// would copy.
func (b *builder) agentDirSources() {
	for _, a := range b.order.Agents {
		if enforce.WritesSource(a.ID, a.Role) {
			continue
		}
		dir := agentwatch.AgentDir(b.runtimeDir, b.order.OrderID, a.ID)
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			if d.IsDir() {
				if rel == "scratch" && a.Role != "teacher" || isBuildOutput(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !enforce.IsSource(b.cfg, path) {
				return nil
			}
			var at time.Time
			if info, err := d.Info(); err == nil {
				at = info.ModTime().UTC()
			}
			b.t.Breaches = append(b.t.Breaches, Breach{At: at, Who: a.ID, Role: a.Role, Rule: "agent-dir-source", Target: filepath.ToSlash(filepath.Join("agents", a.ID, rel)), Source: "agent-dir"})
			return nil
		})
	}
}

// leaseSpan is a simulator lease held from start to end (zero: still
// held), with the UDIDs its clone was seen with.
type leaseSpan struct {
	lease      state.SimLease
	start, end time.Time
	udids      []string
}

// leaseHistory is every simulator lease of the project the acks and
// canonical state record, and the UDIDs the sessions' outputs pair with
// clone names.
type leaseHistory struct {
	spans []leaseSpan
	known map[string]bool
}

// clonePairPattern is a clone name and its UDID side by side in a
// command's output: JSON from sim acquire or sim mine, or a simctl list.
var clonePairPattern = regexp.MustCompile(`(` + regexp.QuoteMeta(state.SimClonePrefix) + `[A-Za-z0-9_-]+)[^\n]{0,24}?([0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})`)

// udidPattern is a simulator UDID.
var udidPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

func (b *builder) leaseHistory() leaseHistory {
	h := leaseHistory{known: map[string]bool{}}
	byID := map[string]*leaseSpan{}
	get := func(id, name string) *leaseSpan {
		if s, ok := byID[id]; ok {
			return s
		}
		s := &leaseSpan{lease: state.SimLease{LeaseID: id, Name: name, Status: state.SimHeld}}
		if orderID, holder, ok := cloneOwner(name, b.order.OrderID); ok {
			s.lease.OrderID, s.lease.AgentID = orderID, holder
		}
		byID[id] = s
		return s
	}
	for _, l := range b.simLeases {
		s := get(l.LeaseID, l.Name)
		s.lease.OrderID, s.lease.AgentID, s.lease.TaskKey = l.OrderID, l.AgentID, l.TaskKey
		if l.Status.HasSlot() && !l.GrantedAt.IsZero() {
			s.start = l.GrantedAt.UTC()
		}
		if l.UDID != "" {
			s.udids = append(s.udids, strings.ToUpper(l.UDID))
		}
	}
	for _, ack := range b.simAcks {
		var result ackResult
		var udid struct {
			UDID string `json:"udid"`
		}
		_ = json.Unmarshal(ack.Result, &result)
		_ = json.Unmarshal(ack.Result, &udid)
		if result.LeaseID == "" {
			continue
		}
		s := get(result.LeaseID, result.Name)
		switch ack.Action {
		case "sim-acquire":
			if (result.Status == "cloning" || result.Status == "held") && (s.start.IsZero() || ack.At.Before(s.start)) {
				s.start = ack.At.UTC()
			}
			if udid.UDID != "" {
				s.udids = append(s.udids, strings.ToUpper(udid.UDID))
			}
		case "sim-release":
			s.end = ack.At.UTC()
		}
	}
	// The sessions' outputs pair clone names with their UDIDs.
	byName := map[string][]string{}
	for _, r := range b.recorded {
		for _, c := range r.raw.calls {
			for _, m := range clonePairPattern.FindAllStringSubmatch(c.Output, -1) {
				byName[m[1]] = append(byName[m[1]], strings.ToUpper(m[2]))
			}
		}
	}
	for _, s := range byID {
		if s.start.IsZero() {
			continue
		}
		s.udids = append(s.udids, byName[s.lease.Name]...)
		for _, u := range s.udids {
			h.known[u] = true
		}
		h.spans = append(h.spans, *s)
	}
	sort.Slice(h.spans, func(i, j int) bool { return h.spans[i].start.Before(h.spans[j].start) })
	return h
}

// cloneOwner reads the order and holder from a clone name of this order;
// another order's clone is owned by "other".
func cloneOwner(name, orderID string) (string, string, bool) {
	if name == "" {
		return "", "", false
	}
	if holder := holderFromCloneName(name, orderID); holder != "" {
		return orderID, holder, true
	}
	return "other", name, true
}

// at is the leases held at t, one per UDID the clone was seen with.
func (h leaseHistory) at(t time.Time) []state.SimLease {
	var leases []state.SimLease
	for _, s := range h.spans {
		if t.Before(s.start) || !s.end.IsZero() && t.After(s.end) {
			continue
		}
		if len(s.udids) == 0 {
			leases = append(leases, s.lease)
		}
		for _, u := range s.udids {
			l := s.lease
			l.UDID = u
			leases = append(leases, l)
		}
	}
	return leases
}

// judges reports whether the history is enough to judge a simulator
// refusal: a UDID no lease was ever seen with may be the caller's own
// clone whose UDID the record does not show, so it is not counted.
func (h leaseHistory) judges(r enforce.Refusal) bool {
	if r.Rule != enforce.RuleSimulator || !udidPattern.MatchString(r.Target) {
		return true
	}
	return h.known[strings.ToUpper(r.Target)]
}

var (
	verifyTotalPattern = regexp.MustCompile(`verify: (\d+) passed, (\d+) failed`)
	xcodeResultPattern = regexp.MustCompile(`\*\* TEST (SUCCEEDED|FAILED) \*\*`)
	executedPattern    = regexp.MustCompile(`Executed (\d+) tests?, with (\d+) failures?`)
	// swiftTestingPattern is Swift Testing's summary: "Test run with 1478
	// tests in 207 suites passed", or failed "with 3 issues".
	swiftTestingPattern = regexp.MustCompile(`Test run with (\d+) tests?(?: in \d+ suites?)? (passed|failed)(?:[^\n]*? with (\d+) issues?)?`)
	// passedTestsPattern and failedTestsPattern are xcresulttool's summary.
	passedTestsPattern = regexp.MustCompile(`"passedTests"\s*:\s*(\d+)`)
	failedTestsPattern = regexp.MustCompile(`"failedTests"\s*:\s*(\d+)`)
)

// totalsFrom reads the test totals a call's output shows: verify.sh's last
// line, xcodebuild's result with the largest Executed count.
func (b *builder) totalsFrom(r recorded, c rawCall) {
	if c.Tool != "Bash" || c.Output == "" {
		return
	}
	total := Total{At: firstTime(c.Done, c.At), Who: r.holder, SessionID: r.sessionID, Source: "session"}
	if m := verifyTotalPattern.FindAllStringSubmatch(c.Output, -1); m != nil {
		last := m[len(m)-1]
		total.Passed, _ = strconv.Atoi(last[1])
		total.Failed, _ = strconv.Atoi(last[2])
		total.Text = last[0]
		b.t.Totals = append(b.t.Totals, total)
		return
	}
	// xcodebuild reports XCTest (Executed N tests) and Swift Testing (Test
	// run with N tests) apart; the run's total is the largest of each.
	xc, xcFailed, xcText := -1, 0, ""
	for _, m := range executedPattern.FindAllStringSubmatch(c.Output, -1) {
		if n, _ := strconv.Atoi(m[1]); n > xc {
			xc, xcText = n, m[0]
			xcFailed, _ = strconv.Atoi(m[2])
		}
	}
	st, stFailed, stText := -1, 0, ""
	for _, m := range swiftTestingPattern.FindAllStringSubmatch(c.Output, -1) {
		if n, _ := strconv.Atoi(m[1]); n > st {
			st, stText, stFailed = n, m[0], 0
			if m[2] == "failed" {
				stFailed, _ = strconv.Atoi(m[3])
			}
		}
	}
	executed, failures := -1, 0
	var counts []string
	for _, part := range []struct {
		n, failed int
		text      string
	}{{xc, xcFailed, xcText}, {st, stFailed, stText}} {
		if part.n >= 0 {
			executed, failures = max(executed, 0)+part.n, failures+part.failed
			counts = append(counts, part.text)
		}
	}
	counted := strings.Join(counts, " + ")
	if m := passedTestsPattern.FindStringSubmatch(c.Output); m != nil {
		p, _ := strconv.Atoi(m[1])
		f := 0
		if fm := failedTestsPattern.FindStringSubmatch(c.Output); fm != nil {
			f, _ = strconv.Atoi(fm[1])
		}
		if p+f > executed {
			executed, failures, counted = p+f, f, fmt.Sprintf("passedTests %d, failedTests %d", p, f)
		}
	}
	// A result line without a count, such as a skill's text quoting it,
	// is no total.
	if executed < 0 {
		return
	}
	parts := []string{counted}
	if result := xcodeResultPattern.FindAllString(c.Output, -1); result != nil {
		parts = append([]string{result[len(result)-1]}, parts...)
	}
	total.Passed, total.Failed = executed-failures, failures
	total.Text = clip(strings.Join(parts, "; "), 200)
	b.t.Totals = append(b.t.Totals, total)
}

var (
	// acceptPattern is a log line accepting an agent's work.
	acceptPattern = regexp.MustCompile(`(?i)^accept\s+(\S+)`)
	// logTotalPatterns are a test total in a log line: "1982 pass/0
	// fail", "2021/0 fail", "1953 pass", "2021 cases".
	logPassFailPattern = regexp.MustCompile(`(?i)\b(\d{3,})\s*(?:pass(?:ed|ing)?|cases|tests)?\s*/\s*(\d+)\s*fail`)
	logPassPattern     = regexp.MustCompile(`(?i)\b(\d{3,})\s+(?:pass(?:ed|ing)?|tests|cases)\b`)
	// explainPattern is log text that accounts for a changed total.
	explainPattern = regexp.MustCompile(`(?i)[^.;,()]*\b(total|gap|fewer|differ(?:s|ent|ence)?|scheme|test ?plan|baseline)\b[^.;,()]*`)
)

// logTotals reads the totals in the log's acceptances and flags each
// change between consecutive accepted totals.
func (b *builder) logTotals() {
	lines := readLog(agentwatch.LogPath(b.runtimeDir, b.order.OrderID))
	prev, prevLine := -1, -1
	for i, l := range lines {
		m := acceptPattern.FindStringSubmatch(l.Text)
		passed, failed, text := logTotal(l.Text)
		if passed < 0 {
			continue
		}
		who := ""
		if m != nil {
			who = strings.TrimSuffix(m[1], ":")
		}
		b.t.Totals = append(b.t.Totals, Total{At: l.At, Who: firstNonEmpty(who, "log"), Source: "log", Accepted: m != nil, Passed: passed, Failed: failed, Text: text})
		if m == nil {
			continue
		}
		if prev >= 0 && passed != prev {
			change := TotalChange{At: l.At, Who: who, From: prev, To: passed}
			for _, between := range lines[prevLine+1 : i+1] {
				if e := explainPattern.FindString(between.Text); e != "" {
					change.Explanation = clip(e, 200)
				}
			}
			b.t.TotalChanges = append(b.t.TotalChanges, change)
		}
		prev, prevLine = passed, i
	}
}

// logTotal is the test total a log line names: passed and failed, and the
// matched text; passed is -1 when it names none.
func logTotal(text string) (int, int, string) {
	if m := logPassFailPattern.FindStringSubmatch(text); m != nil {
		p, _ := strconv.Atoi(m[1])
		f, _ := strconv.Atoi(m[2])
		return p, f, m[0]
	}
	if m := logPassPattern.FindStringSubmatch(text); m != nil {
		p, _ := strconv.Atoi(m[1])
		return p, 0, m[0]
	}
	return -1, 0, ""
}

// timeoutPattern is a tool result cut off by its time limit.
var timeoutPattern = regexp.MustCompile(`Command timed out after ([0-9hms ]+)`)

// timeoutFrom records a call cut off by the provider's time limit, or a
// build the limit interrupted.
func (b *builder) timeoutFrom(r recorded, c rawCall) {
	if c.Tool != "Bash" || c.Done.IsZero() {
		return
	}
	secs := seconds(c.Done.Sub(c.At))
	what := ""
	if m := timeoutPattern.FindStringSubmatch(c.Output); m != nil {
		what = "timed out after " + strings.TrimSpace(m[1])
	} else if strings.Contains(c.Output, "** BUILD INTERRUPTED **") && secs >= 590 {
		what = "BUILD INTERRUPTED after " + dur(secs)
	}
	if what != "" {
		b.t.Timeouts = append(b.t.Timeouts, Timeout{At: c.At, Who: r.holder, SessionID: r.sessionID, Command: clip(c.Command, 200), Seconds: secs, What: what})
	}
}

// sleepPattern is a `sleep N` in a command.
var sleepPattern = regexp.MustCompile(`(?:^|[\s;&|(])sleep\s+(\d+)`)

// sleepSeconds is what a command's sleeps of at least a minute ask for.
func sleepSeconds(command string) (total, longest, count int) {
	for _, m := range sleepPattern.FindAllStringSubmatch(command, -1) {
		n, _ := strconv.Atoi(m[1])
		if n >= 60 {
			total += n
			count++
			longest = max(longest, n)
		}
	}
	return total, longest, count
}

// sleeps sums each holder's waits by sleep.
func (b *builder) sleeps() {
	byWho := map[string]*Sleep{}
	var order []string
	for _, r := range b.recorded {
		for _, c := range r.raw.calls {
			total, longest, count := sleepSeconds(c.Command)
			if count == 0 {
				continue
			}
			s, ok := byWho[r.holder]
			if !ok {
				s = &Sleep{Who: r.holder}
				byWho[r.holder] = s
				order = append(order, r.holder)
			}
			s.Count += count
			s.Seconds += total
			s.Longest = max(s.Longest, longest)
		}
	}
	for _, who := range order {
		b.t.Sleeps = append(b.t.Sleeps, *byWho[who])
	}
	sort.SliceStable(b.t.Sleeps, func(i, j int) bool { return b.t.Sleeps[i].Seconds > b.t.Sleeps[j].Seconds })
}

// holds lists the order's leases held over LongHold and what the holder
// did meanwhile.
func (b *builder) holds() {
	for _, l := range b.t.Leases {
		if l.GrantedAt.IsZero() {
			continue
		}
		to := l.ReleasedAt
		if to.IsZero() {
			to = b.holderEnd(l.Holder)
		}
		if to.Sub(l.GrantedAt) < LongHold {
			continue
		}
		h := Hold{LeaseID: l.LeaseID, Holder: l.Holder, From: l.GrantedAt, To: to, Seconds: seconds(to.Sub(l.GrantedAt))}
		for _, r := range b.recorded {
			if r.holder != l.Holder {
				continue
			}
			for _, c := range r.raw.calls {
				if c.At.Before(h.From) || c.At.After(h.To) {
					continue
				}
				h.Calls++
				total, _, _ := sleepSeconds(c.Command)
				h.SleepSeconds += total
				if total > 0 || waitPattern.MatchString(c.Command) {
					h.WaitSeconds += seconds(firstTime(c.Done, h.To).Sub(c.At))
				}
			}
		}
		b.t.Holds = append(b.t.Holds, h)
	}
}

// holderEnd is when the holder's last session ended, or the timeline's end.
func (b *builder) holderEnd(holder string) time.Time {
	var end time.Time
	for _, r := range b.recorded {
		if r.holder == holder && r.end.After(end) {
			end = r.end
		}
	}
	if end.IsZero() {
		return b.t.End
	}
	return end
}

// steerEnds finds sessions that ended within seconds of a steer to them.
func (b *builder) steerEnds() {
	for _, s := range b.t.Steers {
		if s.Outcome != "steered" {
			continue
		}
		for _, r := range b.recorded {
			if r.holder != s.Target || r.end.Before(s.At) || r.end.Sub(s.At) > steerEndWindow {
				continue
			}
			b.t.Interruptions = append(b.t.Interruptions, Interruption{
				At: r.end, Who: r.holder, SessionID: r.sessionID,
				What: fmt.Sprintf("session ended %s after a steer (%q)", dur(seconds(r.end.Sub(s.At))), clip(s.Message, 80)),
			})
		}
	}
}

// watchStall is the part of `polaris agent watch` output naming stalls.
type watchStall struct {
	Stalled []struct {
		ID          string `json:"id"`
		IdleSeconds int    `json:"idle_seconds"`
	} `json:"stalled"`
}

// falseStalls finds the driver's watch calling an agent stalled while the
// agent was inside a tool call.
func (b *builder) falseStalls() {
	for _, r := range b.recorded {
		if r.who.Role != "driver" {
			continue
		}
		for _, c := range r.raw.calls {
			if !strings.Contains(c.Command, "agent watch") || c.Done.IsZero() {
				continue
			}
			i := strings.Index(c.Output, `{"stalled"`)
			if i < 0 {
				continue
			}
			var w watchStall
			if json.NewDecoder(strings.NewReader(c.Output[i:])).Decode(&w) != nil {
				continue
			}
			for _, st := range w.Stalled {
				if call, ok := b.callAt(st.ID, c.Done); ok {
					b.t.Stalls = append(b.t.Stalls, Stall{
						At: c.Done, Agent: st.ID, IdleSeconds: st.IdleSeconds, Tool: call.Tool, Command: clip(call.Command, 160),
						RunningSeconds: seconds(c.Done.Sub(call.At)), Heartbeat: !call.Progress.IsZero() && c.Done.Sub(call.Progress) < time.Minute,
					})
				}
			}
		}
	}
}

// callAt is the tool call holder was inside at t.
func (b *builder) callAt(holder string, t time.Time) (rawCall, bool) {
	for _, r := range b.recorded {
		if r.holder != holder {
			continue
		}
		for _, c := range r.raw.calls {
			if !c.At.After(t) && (c.Done.IsZero() && !r.end.Before(t) || c.Done.After(t)) {
				return c, true
			}
		}
	}
	return rawCall{}, false
}

func firstTime(times ...time.Time) time.Time {
	for _, t := range times {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}
