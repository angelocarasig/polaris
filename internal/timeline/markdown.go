package timeline

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Markdown renders the timeline for a reader: a summary, then a section
// for each kind of finding, each saying so when it has none. Times are
// UTC.
func Markdown(t Timeline) string {
	var b strings.Builder
	at := timeFormat(t)
	fmt.Fprintf(&b, "# Timeline of %s", t.OrderID)
	if t.Title != "" {
		fmt.Fprintf(&b, ": %s", t.Title)
	}
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "- Status: %s\n", t.Status)
	if t.Branch != "" {
		fmt.Fprintf(&b, "- Branch: %s (base %s, head %s)", t.Branch, short(t.BaseSHA), short(t.HeadSHA))
		if t.PR > 0 {
			fmt.Fprintf(&b, ", PR #%d", t.PR)
		}
		b.WriteString("\n")
	}
	if !t.Start.IsZero() {
		fmt.Fprintf(&b, "- Window: %s to %s UTC (%s)\n", t.Start.Format(dayFormat+" "+at), t.End.Format(dayFormat+" "+at), dur(t.WallSeconds))
	}
	idleGaps := 0
	for _, g := range t.Gaps {
		idleGaps += g.Seconds
	}
	fmt.Fprintf(&b, "- Cost: $%.2f across %d agents and %d stage sessions\n", t.CostUSD, len(t.Agents), stageSessions(t))
	fmt.Fprintf(&b, "- Findings: %d failures, %d steers, %d restarts, %d gaps over %s (%s in all), %d lease waits, %d denials, %d effect failures, %d loop warnings\n",
		len(t.Failures), len(t.Steers), len(t.Restarts), len(t.Gaps), dur(int(GapThreshold/time.Second)), dur(idleGaps),
		leaseWaits(t), len(t.Denials), len(t.Effects), len(t.Warnings))

	section(&b, "Findings", len(t.Findings), func() {
		b.WriteString("Every finding below must appear in the chronicler's report by its ID: reported, or dismissed with the reason.\n\n")
		for _, f := range t.Findings {
			fmt.Fprintf(&b, "- **%s** (%s) %s\n", f.ID, f.Section, f.Summary)
			for _, e := range f.Evidence {
				fmt.Fprintf(&b, "  - %s\n", e)
			}
		}
	})

	section(&b, "Cost by role", len(t.CostByRole), func() {
		b.WriteString("| Role | Agents | Sessions | Cost | Active | Idle |\n|---|---|---|---|---|---|\n")
		for _, r := range t.CostByRole {
			fmt.Fprintf(&b, "| %s | %d | %d | $%.2f | %s | %s |\n", r.Role, r.Agents, r.Sessions, r.CostUSD, dur(r.ActiveSeconds), dur(r.IdleSeconds))
		}
	})

	section(&b, "Agents", len(t.Agents), func() {
		b.WriteString("| Agent | Role | Model | Sessions | Start | End | Active | Idle | Cost | How it ended |\n|---|---|---|---|---|---|---|---|---|---|\n")
		for _, a := range t.Agents {
			model := a.Model
			if a.Effort != "" {
				model += " (" + a.Effort + ")"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | $%.2f | %s |\n",
				a.ID, a.Role, model, sessionsText(a), clock(a.Start, at), clock(a.End, at), dur(a.ActiveSeconds), dur(a.IdleSeconds), a.CostUSD, cell(a.Ended))
		}
		b.WriteString("\nSessions:\n")
		for _, a := range t.Agents {
			for _, s := range a.Attempts {
				writeSession(&b, a.ID, s, at)
			}
		}
	})

	section(&b, "Stages", len(t.Stages), func() {
		for _, st := range t.Stages {
			fmt.Fprintf(&b, "- %d %s (%s): %d sessions\n", st.Index, st.TaskKey, st.Status, len(st.Attempts))
			for _, s := range st.Attempts {
				b.WriteString("  ")
				writeSession(&b, st.TaskKey, s, at)
			}
		}
	})

	section(&b, "Failures", len(t.Failures), func() {
		for _, f := range t.Failures {
			fmt.Fprintf(&b, "- %s %s: %s\n", clock(f.At, at), f.Who, clip(f.What, 300))
		}
	})
	section(&b, "Steers and reopens", len(t.Steers), func() {
		for _, s := range t.Steers {
			fmt.Fprintf(&b, "- %s %s → %s: %s", clock(s.At, at), firstNonEmpty(s.By, "?"), s.Target, s.Outcome)
			if s.Message != "" {
				fmt.Fprintf(&b, " (%q)", clip(s.Message, 160))
			}
			b.WriteString("\n")
		}
	})
	section(&b, "Restarts and reattaches", len(t.Restarts), func() {
		for _, r := range t.Restarts {
			fmt.Fprintf(&b, "- %s %s (%s): %s\n", clock(r.At, at), r.Holder, r.SessionID, r.What)
		}
	})
	section(&b, fmt.Sprintf("Gaps over %s with no activity", dur(int(GapThreshold/time.Second))), len(t.Gaps), func() {
		for _, g := range t.Gaps {
			fmt.Fprintf(&b, "- %s to %s (%s): %s\n", clock(g.Start, at), clock(g.End, at), dur(g.Seconds), strings.Join(g.InFlight, "; "))
		}
	})
	section(&b, "Simulator leases", len(t.Leases), func() {
		for _, l := range t.Leases {
			fmt.Fprintf(&b, "- %s %s (%s): requested %s", l.LeaseID, firstNonEmpty(l.Holder, "?"), firstNonEmpty(l.Status, "?"), clock(l.RequestedAt, at))
			if !l.GrantedAt.IsZero() {
				fmt.Fprintf(&b, ", granted %s", clock(l.GrantedAt, at))
			}
			if !l.ReleasedAt.IsZero() {
				fmt.Fprintf(&b, ", released %s", clock(l.ReleasedAt, at))
			}
			fmt.Fprintf(&b, "; waited %s\n", dur(l.WaitSeconds))
		}
	})
	section(&b, "Enforcement denials", len(t.Denials), func() {
		for _, d := range t.Denials {
			fmt.Fprintf(&b, "- %s %s: %s denied (%s, %s): %s\n", clock(d.At, at), d.Who, firstNonEmpty(d.Tool, "tool"), firstNonEmpty(d.Rule, "rule"), d.Target, d.Reason)
		}
	})
	section(&b, "Role breaches from the record", len(t.Breaches), func() {
		b.WriteString("Every recorded tool call replayed through the enforcement hook's rules, the hook's own denials, writes under /tmp, and source files in agent folders.\n\n")
		for _, br := range t.Breaches {
			outcome := "went through"
			if br.Refused {
				outcome = "refused"
			}
			fmt.Fprintf(&b, "- %s %s: %s %s (%s, from %s)\n", clock(br.At, at), br.Who, br.Rule, outcome, br.Target, br.Source)
		}
	})
	section(&b, "Test totals", len(t.Totals), func() {
		perWho := map[string][]string{}
		var order []string
		for _, tot := range t.Totals {
			key := tot.Who
			if tot.Source == "log" {
				key = "log.md acceptances"
				if !tot.Accepted {
					key = "log.md"
				}
			}
			if _, ok := perWho[key]; !ok {
				order = append(order, key)
			}
			perWho[key] = append(perWho[key], fmt.Sprintf("%s %d/%d", clock(tot.At, at), tot.Passed, tot.Failed))
		}
		b.WriteString("Passed/failed in order:\n\n")
		for _, k := range order {
			fmt.Fprintf(&b, "- %s: %s\n", k, strings.Join(perWho[k], ", "))
		}
		if len(t.TotalChanges) > 0 {
			b.WriteString("\nChanges between accepted totals:\n\n")
			for _, c := range t.TotalChanges {
				why := "no explanation in the log"
				if c.Explanation != "" {
					why = "log: " + c.Explanation
				}
				fmt.Fprintf(&b, "- %s accept %s: %d → %d (%s)\n", clock(c.At, at), c.Who, c.From, c.To, why)
			}
		}
	})
	section(&b, "Waiting: time limits, sleeps and long holds", len(t.Timeouts)+len(t.Sleeps)+len(t.Holds), func() {
		for _, to := range t.Timeouts {
			fmt.Fprintf(&b, "- %s %s cut off: %s (`%s`)\n", clock(to.At, at), to.Who, to.What, backticks(to.Command))
		}
		for _, s := range t.Sleeps {
			fmt.Fprintf(&b, "- %s slept %d times, %s in all, longest %s\n", s.Who, s.Count, dur(s.Seconds), dur(s.Longest))
		}
		for _, h := range t.Holds {
			fmt.Fprintf(&b, "- %s held %s for %s (%s to %s): %d calls, %s asked of sleep, %s in waiting calls\n",
				h.Holder, h.LeaseID, dur(h.Seconds), clock(h.From, at), clock(h.To, at), h.Calls, dur(h.SleepSeconds), dur(h.WaitSeconds))
		}
	})
	section(&b, "Interrupted sessions", len(t.Interruptions), func() {
		for _, i := range t.Interruptions {
			fmt.Fprintf(&b, "- %s %s (%s): %s\n", clock(i.At, at), i.Who, i.SessionID, i.What)
		}
	})
	section(&b, "Stall flags during a running tool call", len(t.Stalls), func() {
		for _, s := range t.Stalls {
			fmt.Fprintf(&b, "- %s %s flagged stalled (idle %s) %s into %s `%s`, heartbeat %v\n", clock(s.At, at), s.Agent, dur(s.IdleSeconds), dur(s.RunningSeconds), s.Tool, backticks(s.Command), s.Heartbeat)
		}
	})
	section(&b, "Verification runs", len(t.Verification), func() {
		for _, r := range t.Verification {
			fmt.Fprintf(&b, "- %s %s: `%s`\n", clock(r.At, at), r.Who, strings.ReplaceAll(r.Command, "`", "'"))
		}
	})
	section(&b, "Effect failures", len(t.Effects), func() {
		for _, e := range t.Effects {
			fmt.Fprintf(&b, "- %s %s %s (%s, %d attempts): %s\n", clock(e.At, at), e.Type, e.EffectID, e.Status, e.Attempts, clip(e.Error, 300))
		}
	})
	section(&b, "Loop warnings", len(t.Warnings), func() {
		for _, w := range t.Warnings {
			fmt.Fprintf(&b, "- %s %s %s%s\n", clock(w.At, at), strings.ToLower(w.Level), w.Message, attrsText(w.Attrs))
		}
	})
	section(&b, "Loop events", len(t.LoopEvents), func() {
		for _, e := range t.LoopEvents {
			fmt.Fprintf(&b, "- %s %s", clock(e.At, at), e.Type)
			if e.Detail != "" {
				fmt.Fprintf(&b, ": %s", clip(e.Detail, 300))
			}
			b.WriteString("\n")
		}
	})
	return b.String()
}

const dayFormat = "2006-01-02"

// timeFormat is the clock format: with the date when the order spans
// more than one day.
func timeFormat(t Timeline) string {
	if t.Start.Format(dayFormat) != t.End.Format(dayFormat) {
		return "01-02 15:04:05"
	}
	return "15:04:05"
}

func section(b *strings.Builder, title string, n int, body func()) {
	fmt.Fprintf(b, "\n## %s\n\n", title)
	if n == 0 {
		b.WriteString("None recorded.\n")
		return
	}
	body()
}

func writeSession(b *strings.Builder, who string, s Session, at string) {
	fmt.Fprintf(b, "- %s %s %s (%s): %s to %s, %s active, %s idle, $%.2f, %d events",
		who, s.Kind, s.SessionID, s.Status, clock(s.Start, at), clock(s.End, at), dur(s.ActiveSeconds), dur(s.IdleSeconds), s.CostUSD, s.Events)
	if !s.Recorded {
		b.WriteString(", no session directory")
	}
	if s.Status == "running" && s.CostUSD == 0 {
		b.WriteString(", cost not reported until its turn ends")
	}
	if detail := firstNonEmpty(s.Error, s.Reason); detail != "" {
		fmt.Fprintf(b, "; %s", clip(detail, 200))
	}
	b.WriteString("\n")
}

func sessionsText(a Agent) string {
	text := fmt.Sprint(a.Sessions)
	var extra []string
	for _, p := range []struct {
		n    int
		what string
	}{{a.Resumes, "resumed"}, {a.Reopens, "reopened"}, {a.Retries, "retried"}} {
		if p.n > 0 {
			extra = append(extra, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	if len(extra) > 0 {
		text += " (" + strings.Join(extra, ", ") + ")"
	}
	return text
}

func stageSessions(t Timeline) int {
	n := 0
	for _, s := range t.Stages {
		n += len(s.Attempts)
	}
	return n
}

func leaseWaits(t Timeline) int {
	n := 0
	for _, l := range t.Leases {
		if l.WaitSeconds > 0 {
			n++
		}
	}
	return n
}

func attrsText(attrs map[string]string) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+clip(attrs[k], 160))
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func clock(t time.Time, format string) string {
	if t.IsZero() {
		return "?"
	}
	return t.UTC().Format(format)
}

func cell(s string) string {
	return strings.ReplaceAll(clip(s, 200), "|", "/")
}

func short(sha string) string {
	if sha == "" {
		return "?"
	}
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// dur is a duration in seconds as 1h02m, 9m14s or 40s.
func dur(secs int) string {
	d := time.Duration(secs) * time.Second
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}
