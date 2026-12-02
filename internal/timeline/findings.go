package timeline

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/enforce"
)

// Finding sections, in the order the findings list them.
const (
	SectionBreaches     = "breaches"
	SectionVerification = "verification"
	SectionWaiting      = "waiting"
	SectionRuns         = "runs"
	SectionStalls       = "stalls"
	SectionModels       = "models"
)

// findingPrefix is each section's finding ID prefix.
var findingPrefix = map[string]string{
	SectionBreaches: "breach", SectionVerification: "verify", SectionWaiting: "wait",
	SectionRuns: "run", SectionStalls: "stall", SectionModels: "model",
}

// longLeaseWait is the shortest wait for a simulator reported as a
// finding.
const longLeaseWait = 5 * time.Minute

// maxEvidence caps the evidence lines one finding lists.
const maxEvidence = 5

// findings lists every problem the sections hold, one finding per problem
// (breaches grouped by who, rule and whether they were refused), numbered
// per section in time order.
func (b *builder) findings() {
	at := timeFormat(b.t)
	counts := map[string]int{}
	add := func(section, summary string, evidence ...string) {
		counts[section]++
		if len(evidence) > maxEvidence {
			more := len(evidence) - maxEvidence
			evidence = append(evidence[:maxEvidence:maxEvidence], fmt.Sprintf("… and %d more", more))
		}
		if evidence == nil {
			evidence = []string{}
		}
		b.t.Findings = append(b.t.Findings, Finding{
			ID: fmt.Sprintf("%s-%d", findingPrefix[section], counts[section]), Section: section, Summary: summary, Evidence: evidence,
		})
	}

	// Breaches, grouped.
	type breachKey struct {
		who, rule string
		refused   bool
	}
	var keys []breachKey
	groups := map[breachKey][]Breach{}
	for _, br := range b.t.Breaches {
		k := breachKey{br.Who, br.Rule, br.Refused}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], br)
	}
	for _, k := range keys {
		list := groups[k]
		outcome := "went through"
		switch {
		case k.refused:
			outcome = "refused by the hook"
		case k.rule == "agent-dir-source":
			outcome = "on disk now"
		}
		role := list[0].Role
		who := k.who
		if role != "" {
			who += " (" + role + ")"
		}
		summary := fmt.Sprintf("%s: %d %s %s", who, len(list), ruleText(k.rule), outcome)
		var evidence []string
		for _, br := range list {
			evidence = append(evidence, breachEvidence(br, at))
		}
		add(SectionBreaches, summary, evidence...)
	}

	// Verification totals.
	for _, c := range b.t.TotalChanges {
		if c.Explanation != "" {
			continue
		}
		add(SectionVerification, fmt.Sprintf("accepted test total changed %d → %d (accept %s) with no explanation in the log", c.From, c.To, firstNonEmpty(c.Who, "?")),
			fmt.Sprintf("log.md %s: accept %s at %d", clock(c.At, at), c.Who, c.To), "totals: "+acceptedTotals(b.t.Totals))
	}

	// Waiting.
	for _, t := range b.t.Timeouts {
		add(SectionWaiting, fmt.Sprintf("%s: a Bash call was cut off by the time limit (%s)", t.Who, t.What),
			fmt.Sprintf("%s %s: `%s`", clock(t.At, at), t.SessionID, backticks(t.Command)))
	}
	for _, s := range b.t.Sleeps {
		add(SectionWaiting, fmt.Sprintf("%s waited by sleep: %d sleeps, %s in all, longest %s", s.Who, s.Count, dur(s.Seconds), dur(s.Longest)))
	}
	for _, l := range b.t.Leases {
		switch {
		case l.EndedWithoutGrant:
			add(SectionWaiting, fmt.Sprintf("%s's simulator request %s ended without a simulator after %s queued", firstNonEmpty(l.Holder, "?"), l.LeaseID, dur(l.WaitSeconds)),
				fmt.Sprintf("%s requested %s, status %s", l.LeaseID, clock(l.RequestedAt, at), firstNonEmpty(l.Status, "?")))
		case l.WaitSeconds >= int(longLeaseWait/time.Second):
			add(SectionWaiting, fmt.Sprintf("%s waited %s for simulator %s", firstNonEmpty(l.Holder, "?"), dur(l.WaitSeconds), l.LeaseID),
				fmt.Sprintf("%s requested %s, granted %s", l.LeaseID, clock(l.RequestedAt, at), clock(l.GrantedAt, at)))
		}
	}
	for _, g := range b.t.Gaps {
		add(SectionWaiting, fmt.Sprintf("%s with no recorded activity", dur(g.Seconds)),
			fmt.Sprintf("%s to %s: %s", clock(g.Start, at), clock(g.End, at), clip(strings.Join(g.InFlight, "; "), 300)))
	}
	for _, h := range b.t.Holds {
		add(SectionWaiting, fmt.Sprintf("%s held simulator %s for %s; meanwhile %d tool calls, %s asked of sleep, %s in waiting calls", h.Holder, h.LeaseID, dur(h.Seconds), h.Calls, dur(h.SleepSeconds), dur(h.WaitSeconds)),
			fmt.Sprintf("%s held %s to %s", h.LeaseID, clock(h.From, at), clock(h.To, at)))
	}

	// Earlier runs and Polaris failures.
	for _, st := range b.t.Stages {
		for _, s := range st.Attempts {
			if s.Kind == "earlier run" {
				add(SectionRuns, fmt.Sprintf("an earlier run of stage %d (%s) was thrown away: %s", st.Index, st.TaskKey, s.Status),
					fmt.Sprintf("%s %s to %s, $%.2f", s.SessionID, clock(s.Start, at), clock(s.End, at), s.CostUSD))
			}
		}
	}
	for _, f := range b.t.Failures {
		add(SectionRuns, fmt.Sprintf("%s: %s", f.Who, clip(f.What, 200)), fmt.Sprintf("%s %s", clock(f.At, at), firstNonEmpty(f.SessionID, "control ack")))
	}
	for _, a := range b.t.Agents {
		if a.Discarded || a.Status == "stopped" || a.Status == "failed" {
			add(SectionRuns, fmt.Sprintf("%s (%s) %s", a.ID, a.Role, a.Ended), fmt.Sprintf("%d sessions, $%.2f", a.Sessions, a.CostUSD))
		}
	}
	for _, r := range restartGroups(b.t.Restarts) {
		add(SectionRuns, r.summary, r.evidence...)
	}
	for _, e := range b.t.LoopEvents {
		if strings.Contains(e.Type, "fail") || strings.Contains(e.Type, "requeue") || strings.Contains(e.Type, "cancel") {
			add(SectionRuns, fmt.Sprintf("loop event %s: %s", e.Type, clip(e.Detail, 200)), clock(e.At, at)+" loop-events.ndjson")
		}
	}
	warnings := map[string][]string{}
	var messages []string
	for _, w := range b.t.Warnings {
		if _, ok := warnings[w.Message]; !ok {
			messages = append(messages, w.Message)
		}
		warnings[w.Message] = append(warnings[w.Message], clock(w.At, at)+attrsText(w.Attrs))
	}
	for _, m := range messages {
		add(SectionRuns, fmt.Sprintf("loop warning ×%d: %s", len(warnings[m]), clip(m, 200)), warnings[m]...)
	}
	for _, i := range b.t.Interruptions {
		add(SectionRuns, fmt.Sprintf("%s: %s", i.Who, i.What), fmt.Sprintf("%s %s", clock(i.At, at), i.SessionID))
	}

	// Stalls.
	for _, s := range b.t.Stalls {
		add(SectionStalls, fmt.Sprintf("the driver's watch called %s stalled (idle %s) while it was %s into a %s call", s.Agent, dur(s.IdleSeconds), dur(s.RunningSeconds), s.Tool),
			fmt.Sprintf("%s: `%s`, heartbeat %v", clock(s.At, at), backticks(s.Command), s.Heartbeat))
	}

	// Models: an agent on a costlier model than its role's default.
	for _, a := range b.t.Agents {
		def, _ := config.AgentsConfig{}.RoleDefaults(a.Role)
		if def != "" && modelTier(a.Model) > modelTier(def) {
			add(SectionModels, fmt.Sprintf("%s (%s) ran on %s, above its role's default %s", a.ID, a.Role, a.Model, def), fmt.Sprintf("$%.2f over %s active", a.CostUSD, dur(a.ActiveSeconds)))
		}
	}
}

// modelTier ranks a model by cost: haiku, sonnet, opus; 0 when unknown.
func modelTier(model string) int {
	model = strings.ToLower(model)
	switch {
	case strings.Contains(model, "opus"):
		return 3
	case strings.Contains(model, "sonnet"):
		return 2
	case strings.Contains(model, "haiku"):
		return 1
	}
	return 0
}

// ruleText names a breach rule for a reader.
func ruleText(rule string) string {
	switch rule {
	case enforce.RuleSourceWrite:
		return "source writes by a role that does not write source"
	case enforce.RuleGitWorktree:
		return "git worktree changes outside Polaris"
	case enforce.RuleSimulator:
		return "uses of a simulator not leased to it"
	case enforce.RuleNewMarkdown:
		return "new markdown files"
	case enforce.RuleGitForceAdd:
		return "files the project ignores forced into a commit with git add --force"
	case enforce.RuleSleepPoll:
		return "loops that sleep between checks instead of polaris job wait or sim acquire --wait"
	case "tmp":
		return "writes under the shared /tmp"
	case "agent-dir-source":
		return "source files left in its agent folder"
	case "copied-from-agent":
		return "copies out of another agent's folder (its work was the other agent's)"
	}
	return rule
}

func breachEvidence(br Breach, at string) string {
	text := clock(br.At, at)
	if br.SessionID != "" {
		text += " " + br.SessionID
	}
	if br.Tool != "" {
		text += " " + br.Tool
	}
	text += ": " + br.Target
	if br.Command != "" && br.Command != br.Target {
		text += " in `" + backticks(clip(br.Command, 140)) + "`"
	}
	return text
}

func backticks(s string) string { return strings.ReplaceAll(s, "`", "'") }

// acceptedTotals is the log's accepted totals in order, as 1982 → 1470.
func acceptedTotals(totals []Total) string {
	var parts []string
	for _, t := range totals {
		if t.Accepted {
			parts = append(parts, fmt.Sprint(t.Passed))
		}
	}
	return strings.Join(parts, " → ")
}

type restartGroup struct {
	summary  string
	evidence []string
}

// restartGroups folds the reattaches of one Polaris restart into one
// finding; each restart that ended a session stays its own.
func restartGroups(restarts []Restart) []restartGroup {
	var groups []restartGroup
	var last time.Time
	for _, r := range restarts {
		line := fmt.Sprintf("%s %s (%s)", r.At.UTC().Format("15:04:05"), r.Holder, r.SessionID)
		if strings.HasPrefix(r.What, "reattached") && len(groups) > 0 && r.At.Sub(last) < time.Minute && strings.HasPrefix(groups[len(groups)-1].summary, "polaris restarted") {
			g := &groups[len(groups)-1]
			g.evidence = append(g.evidence, line)
			g.summary = fmt.Sprintf("polaris restarted at %s: %d sessions reattached", r.At.UTC().Format("15:04:05"), len(g.evidence))
			last = r.At
			continue
		}
		if strings.HasPrefix(r.What, "reattached") {
			groups = append(groups, restartGroup{summary: fmt.Sprintf("polaris restarted at %s: 1 sessions reattached", r.At.UTC().Format("15:04:05")), evidence: []string{line}})
		} else {
			groups = append(groups, restartGroup{summary: fmt.Sprintf("%s: a restart ended its session: %s", r.Holder, clip(r.What, 160)), evidence: []string{line}})
		}
		last = r.At
	}
	return groups
}

// sortRecordLists puts the record's lists in time order.
func (b *builder) sortRecordLists() {
	sort.SliceStable(b.t.Breaches, func(i, j int) bool { return b.t.Breaches[i].At.Before(b.t.Breaches[j].At) })
	sort.SliceStable(b.t.Totals, func(i, j int) bool { return b.t.Totals[i].At.Before(b.t.Totals[j].At) })
	sort.SliceStable(b.t.Timeouts, func(i, j int) bool { return b.t.Timeouts[i].At.Before(b.t.Timeouts[j].At) })
	sort.SliceStable(b.t.Holds, func(i, j int) bool { return b.t.Holds[i].From.Before(b.t.Holds[j].From) })
	sort.SliceStable(b.t.Interruptions, func(i, j int) bool { return b.t.Interruptions[i].At.Before(b.t.Interruptions[j].At) })
	sort.SliceStable(b.t.Stalls, func(i, j int) bool { return b.t.Stalls[i].At.Before(b.t.Stalls[j].At) })
}
