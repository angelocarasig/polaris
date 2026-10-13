// Package metrics computes the dashboard's trust metrics from git, GitHub
// and Polaris state, with no store of its own: merged PRs, reverts, lint
// rules, comments and ratchet counts over time, and each ticket's outcome,
// time and cost by role.
package metrics

import "time"

// Report is the dashboard's trust metrics over a window of months, oldest
// first.
type Report struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Ref is the base branch measured; Head the commit it was at.
	Ref    string   `json:"ref"`
	Head   string   `json:"head"`
	Months []string `json:"months"`
	// MergedPRs are the PRs merged per month; nil when GitHub could not be
	// read, which Warnings says.
	MergedPRs []MonthValue  `json:"merged_prs" tstype:"MonthValue[] | null"`
	Reverts   []RevertMonth `json:"reverts"`
	// LintRules, Comments and Ratchets are measured at each month's last
	// commit on Ref; months before its first commit have none.
	LintRules []RuleSample    `json:"lint_rules"`
	Comments  []CountSample   `json:"comments"`
	Ratchets  []RatchetSample `json:"ratchets"`
	Tickets   TicketStats     `json:"tickets"`
	// Warnings name what could not be measured, each as "<source>: <why>".
	Warnings []string `json:"warnings"`
	// Measuring counts the months whose last commit is still being
	// measured in the background; their samples join a later report.
	Measuring int `json:"measuring"`
}

// MonthValue is one month's count, by month (YYYY-MM).
type MonthValue struct {
	Month string `json:"month"`
	Value int    `json:"value"`
}

// RevertMonth is one month's first-parent commits on the base branch and
// how many of them revert another.
type RevertMonth struct {
	Month   string `json:"month"`
	Commits int    `json:"commits"`
	Reverts int    `json:"reverts"`
}

// MonthSHA is the base branch's last commit by a month's end.
type MonthSHA struct {
	Month string `json:"month"`
	SHA   string `json:"sha"`
}

// SourceCount is how many lint rules one config turns on.
type SourceCount struct {
	Source string `json:"source"`
	Count  int    `json:"count"`
}

// RuleSample is the lint rules at a month's last commit, by config.
type RuleSample struct {
	Month   string        `json:"month"`
	SHA     string        `json:"sha"`
	Sources []SourceCount `json:"sources"`
}

// CountSample is one count at a month's last commit.
type CountSample struct {
	Month string `json:"month"`
	SHA   string `json:"sha"`
	Count int    `json:"count"`
}

// NamedCount is one ratchet pattern's count.
type NamedCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// RatchetSample is each ratchet pattern's count at a month's last commit.
type RatchetSample struct {
	Month  string       `json:"month"`
	SHA    string       `json:"sha"`
	Counts []NamedCount `json:"counts"`
}

// Outcome is where a ticket ended up, or is now.
type Outcome string

// Ticket outcomes, in the order the report lists them.
const (
	OutcomeMerged     Outcome = "merged"
	OutcomeClosed     Outcome = "closed"
	OutcomeCancelled  Outcome = "cancelled"
	OutcomeFailed     Outcome = "failed"
	OutcomeInReview   Outcome = "in_review"
	OutcomeInProgress Outcome = "in_progress"
)

// OutcomeCount is how many tickets have one outcome.
type OutcomeCount struct {
	Outcome Outcome `json:"outcome"`
	Count   int     `json:"count"`
}

// MonthMedian is the median time of the tickets merged in a month.
type MonthMedian struct {
	Month   string `json:"month"`
	Tickets int    `json:"tickets"`
	// MedianHours is nil when no ticket merged that month.
	MedianHours *float64 `json:"median_hours" tstype:"number | null,required"`
}

// TicketStats are the tickets Polaris delivered: each tracked issue's order.
type TicketStats struct {
	Outcomes []OutcomeCount `json:"outcomes"`
	// MedianHours is the median time from an order's creation to the end of
	// its last run, over the tickets merged within the report's months;
	// nil when none did.
	MedianHours *float64      `json:"median_hours" tstype:"number | null,required"`
	Monthly     []MonthMedian `json:"monthly"`
	Cost        CostStats     `json:"cost"`
}

// Class is whether a role generates the change or verifies it.
type Class string

// Role classes.
const (
	ClassGeneration   Class = "generation"
	ClassVerification Class = "verification"
	ClassOther        Class = "other"
)

// CostStats is what merged tickets cost, by the role of each session.
type CostStats struct {
	// Tickets is how many tickets merged within the report's months, which
	// the per-ticket figures divide by.
	Tickets int        `json:"tickets"`
	Roles   []RoleCost `json:"roles"`
	// Classes are generation, then verification, then other when any role
	// is neither.
	Classes []ClassCost `json:"classes"`
}

// RoleCost is one role's spend on merged tickets.
type RoleCost struct {
	Role         string  `json:"role"`
	Class        Class   `json:"class"`
	TotalUSD     float64 `json:"total_usd"`
	PerTicketUSD float64 `json:"per_ticket_usd"`
}

// ClassCost is one class's spend on merged tickets, and its share of all.
type ClassCost struct {
	Class        Class   `json:"class"`
	TotalUSD     float64 `json:"total_usd"`
	PerTicketUSD float64 `json:"per_ticket_usd"`
	SharePct     float64 `json:"share_pct"`
}
