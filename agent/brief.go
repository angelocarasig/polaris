package agent

import (
	"fmt"
	"path/filepath"
	"strings"
)

// The handover documents of an order live under
// <runtimeDir>/orders/<order>/: the driver's plan.md and its append-only
// decision log.md, and agents/<agent>/ with each agent's brief.md and
// report.md.

// OrderDir is the directory of an order's handover documents.
func OrderDir(runtimeDir, orderID string) string {
	return filepath.Join(runtimeDir, "orders", orderID)
}

// PlanPath is the driver's plan for the order.
func PlanPath(runtimeDir, orderID string) string {
	return filepath.Join(OrderDir(runtimeDir, orderID), "plan.md")
}

// LogPath is the driver's decision log, which it only appends to.
func LogPath(runtimeDir, orderID string) string {
	return filepath.Join(OrderDir(runtimeDir, orderID), "log.md")
}

// LoopRecordPath is the loop's own record of the order, one JSON line per
// entry: the warnings it logged naming the order, and the sessions it
// reattached after a restart. `polaris order timeline` reads it.
func LoopRecordPath(runtimeDir, orderID string) string {
	return filepath.Join(OrderDir(runtimeDir, orderID), "loop.ndjson")
}

// AgentDir is the directory of an agent's brief and report.
func AgentDir(runtimeDir, orderID, agentID string) string {
	return filepath.Join(OrderDir(runtimeDir, orderID), "agents", agentID)
}

// BriefPath is the brief the agent works from.
func BriefPath(runtimeDir, orderID, agentID string) string {
	return filepath.Join(AgentDir(runtimeDir, orderID, agentID), "brief.md")
}

// ReportPath is the report the agent hands back.
func ReportPath(runtimeDir, orderID, agentID string) string {
	return filepath.Join(AgentDir(runtimeDir, orderID, agentID), "report.md")
}

// Brief is what an agent is told to do: the goal and how to tell it is
// met, what to read first, what not to do, where to work, and what to hand
// back.
type Brief struct {
	OrderID string
	AgentID string
	Role    string
	Goal    string
	// Criteria tell the goal is met.
	Criteria []string
	// Inputs are paths to read first, such as earlier agents' reports.
	Inputs      []string
	Constraints []string
	// Scope is the files or areas the agent works in.
	Scope []string
	// ReportFormat is what the report holds; empty for the default.
	ReportFormat string
	// Notes is free text from the spawner, added at the end.
	Notes string
}

// DefaultReportFormat is what a report holds unless the brief says
// otherwise.
const DefaultReportFormat = "A markdown summary: what you did, what you found, what is left, and the files you changed, with each success criterion marked met or not met and why."

// RenderBrief is the brief as markdown, the agent's brief.md.
func RenderBrief(b Brief) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Brief: %s (%s), order %s\n", b.AgentID, b.Role, b.OrderID)
	section := func(title, body string) {
		fmt.Fprintf(&out, "\n## %s\n\n%s\n", title, body)
	}
	section("Goal", strings.TrimSpace(b.Goal))
	section("Success criteria", bullets(b.Criteria))
	section("Inputs", bullets(b.Inputs))
	section("Constraints", bullets(b.Constraints))
	section("Scope", bullets(b.Scope))
	format := strings.TrimSpace(b.ReportFormat)
	if format == "" {
		format = DefaultReportFormat
	}
	section("Report", format+"\n\nYou are done only when you have registered it with `polaris agent report --summary <file>` "+
		"(add `--blocked` if you cannot go on without the driver). Ending without a report counts as not done.")
	if notes := strings.TrimSpace(b.Notes); notes != "" {
		section("Notes", notes)
	}
	return out.String()
}

// CriteriaList is the success criteria as a markdown list after a heading
// line, or "" without criteria.
func CriteriaList(criteria []string) string {
	if len(criteria) == 0 {
		return ""
	}
	return "Success criteria:\n" + bullets(criteria) + "\n"
}

// GoalNotMet is what an agent that tried to end without a report is told,
// by the stop hook or the session that resumes it.
func GoalNotMet(goal string, criteria []string) string {
	return "Goal not met yet: you have not registered a report. Your goal: " + strings.TrimSpace(goal) + "\n" +
		CriteriaList(criteria) +
		"Keep working until it is met, then register your report with `polaris agent report --summary <file>`. " +
		"If you cannot go on without the driver, report with `--blocked` and say what you need."
}

// Reopened is what a finished agent hears when it is reopened with a
// message, such as its teacher's corrections.
func Reopened(message string) string {
	return "You are reopened: your earlier report no longer counts. Do this, exactly:\n\n" + strings.TrimSpace(message) + "\n\n" +
		"Run the checks your instructions name again, then register your report again with `polaris agent report --summary <file>`."
}

// DriverNotReady is what a driver hears when it ends its turn before
// finishing its order.
func DriverNotReady() string {
	return "Order not ready yet: you have not run `polaris order ready`. Keep driving: check in with `polaris agent watch`, " +
		"finish the pipeline in your plan.md, then run `polaris order ready`. " +
		"If an escalation leaves the ticket undeliverable, write the reason in log.md and end your turn again."
}

// bullets is a markdown list of the non-empty items, or "None.".
func bullets(items []string) string {
	var lines []string
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			lines = append(lines, "- "+item)
		}
	}
	if len(lines) == 0 {
		return "None."
	}
	return strings.Join(lines, "\n")
}
