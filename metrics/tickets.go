package metrics

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/angelocarasig/polaris/internal/state"
)

// SessionCosts is each session's total cost in USD, by session ID.
type SessionCosts map[string]float64

// ReadSessionCosts reads each session's total_cost_usd from its meta.json
// under runtimeDir/sessions. A session whose meta.json cannot be read is
// left out; no sessions folder is no costs.
func ReadSessionCosts(runtimeDir string) (SessionCosts, error) {
	costs := SessionCosts{}
	entries, err := os.ReadDir(filepath.Join(runtimeDir, "sessions"))
	if errors.Is(err, fs.ErrNotExist) {
		return costs, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(runtimeDir, "sessions", entry.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var meta struct {
			TotalCostUSD *float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(data, &meta) != nil || meta.TotalCostUSD == nil {
			continue
		}
		costs[entry.Name()] = *meta.TotalCostUSD
	}
	return costs, nil
}

// roleClasses says which roles write the change and which check it. A
// stage's session counts as its kind's role: the drive stage as the
// driver, land (rebase, CI, merge) as verification, resolve (conflicts) as
// generation, and the older work and proof stages likewise.
var roleClasses = map[string]Class{
	"driver": ClassGeneration, "gatherer": ClassGeneration, "teacher": ClassGeneration,
	"student": ClassGeneration, "scribe": ClassGeneration, "resolve": ClassGeneration, "work": ClassGeneration,
	"reviewer": ClassVerification, "auditor": ClassVerification, "tester": ClassVerification,
	"pilot": ClassVerification, "profiler": ClassVerification, "chronicler": ClassVerification,
	"land": ClassVerification, "proof": ClassVerification,
}

// RoleClass is whether role generates the change or verifies it; other
// for a role it does not know.
func RoleClass(role string) Class {
	if class, ok := roleClasses[role]; ok {
		return class
	}
	return ClassOther
}

// stageRole is the role a stage's sessions count as.
func stageRole(kind state.StageKind) string {
	switch kind {
	case state.StageKindDrive:
		return "driver"
	case state.StageKindLand:
		return "land"
	case state.StageKindResolve:
		return "resolve"
	case state.StageKindProof:
		return "proof"
	default:
		return "work"
	}
}

// outcomeOrder is the order the report lists outcomes in.
var outcomeOrder = []Outcome{OutcomeMerged, OutcomeClosed, OutcomeCancelled, OutcomeFailed, OutcomeInReview, OutcomeInProgress}

// isTicket reports an order that delivers a tracked issue.
func isTicket(order state.OrderNode) bool {
	return order.Delivery != nil && order.Delivery.Tracker.Key != ""
}

func outcome(order state.OrderNode) Outcome {
	switch order.Status {
	case state.OrderCompleted:
		return OutcomeMerged
	case state.OrderCancelled:
		if order.Delivery.PRNumber != 0 {
			return OutcomeClosed
		}
		return OutcomeCancelled
	case state.OrderFailed:
		return OutcomeFailed
	case state.OrderInReview, state.OrderLanding:
		return OutcomeInReview
	default:
		return OutcomeInProgress
	}
}

// lastRunEnd is when the order's last run, of a stage or an agent, ended.
func lastRunEnd(order state.OrderNode) time.Time {
	var end time.Time
	visit := func(attempts []state.AttemptNode) {
		for _, a := range attempts {
			if a.CompletedAt.After(end) {
				end = a.CompletedAt
			}
		}
	}
	for _, stage := range order.Stages {
		visit(stage.Attempts)
	}
	for _, agent := range order.Agents {
		visit(agent.Attempts)
	}
	return end
}

// Tickets sorts every ticket in canonical state by outcome. For the ones
// merged within months it times each (from the order's creation to the end
// of its last run), overall and by the month it merged, and adds up what
// they cost by role. Orders that track no issue are not tickets.
func Tickets(st state.State, costs SessionCosts, months []string) TicketStats {
	inWindow := make(map[string]bool, len(months))
	for _, m := range months {
		inWindow[m] = true
	}
	counts := map[Outcome]int{}
	byMonth := map[string][]float64{}
	var hours []float64
	spend := map[string]float64{}
	merged := 0
	for _, order := range st.Orders {
		if !isTicket(order) {
			continue
		}
		result := outcome(order)
		counts[result]++
		if result != OutcomeMerged {
			continue
		}
		// Time and cost cover the tickets merged in the window, as the
		// revert rate covers its commits.
		end := lastRunEnd(order)
		if !inWindow[end.UTC().Format(monthLayout)] {
			continue
		}
		merged++
		if !order.CreatedAt.IsZero() && end.After(order.CreatedAt) {
			h := end.Sub(order.CreatedAt).Hours()
			hours = append(hours, h)
			month := end.UTC().Format(monthLayout)
			byMonth[month] = append(byMonth[month], h)
		}
		for role, usd := range ticketSpend(order, costs) {
			spend[role] += usd
		}
	}

	stats := TicketStats{MedianHours: median(hours), Monthly: make([]MonthMedian, 0, len(months))}
	for _, o := range outcomeOrder {
		stats.Outcomes = append(stats.Outcomes, OutcomeCount{Outcome: o, Count: counts[o]})
	}
	for _, m := range months {
		stats.Monthly = append(stats.Monthly, MonthMedian{Month: m, Tickets: len(byMonth[m]), MedianHours: median(byMonth[m])})
	}
	stats.Cost = costStats(spend, merged)
	return stats
}

// ticketSpend is one ticket's cost by role, each session counted once.
func ticketSpend(order state.OrderNode, costs SessionCosts) map[string]float64 {
	spend := map[string]float64{}
	seen := map[string]bool{}
	add := func(role string, attempts []state.AttemptNode) {
		for _, a := range attempts {
			if a.SessionID == "" || seen[a.SessionID] {
				continue
			}
			seen[a.SessionID] = true
			spend[role] += costs[a.SessionID]
		}
	}
	for _, stage := range order.Stages {
		add(stageRole(stage.Kind), stage.Attempts)
	}
	for _, agent := range order.Agents {
		role := agent.Role
		if role == "" {
			role = "agent"
		}
		add(role, agent.Attempts)
	}
	return spend
}

// costStats divides each role's and class's spend by the merged tickets.
func costStats(spend map[string]float64, tickets int) CostStats {
	stats := CostStats{Tickets: tickets, Roles: []RoleCost{}, Classes: []ClassCost{}}
	if tickets == 0 {
		return stats
	}
	classTotals := map[Class]float64{}
	all := 0.0
	for role, usd := range spend {
		class := RoleClass(role)
		stats.Roles = append(stats.Roles, RoleCost{Role: role, Class: class, TotalUSD: round(usd, 6), PerTicketUSD: round(usd/float64(tickets), 6)})
		classTotals[class] += usd
		all += usd
	}
	rank := map[Class]int{ClassGeneration: 0, ClassVerification: 1, ClassOther: 2}
	sort.Slice(stats.Roles, func(i, j int) bool {
		a, b := stats.Roles[i], stats.Roles[j]
		if a.Class != b.Class {
			return rank[a.Class] < rank[b.Class]
		}
		if a.TotalUSD != b.TotalUSD {
			return a.TotalUSD > b.TotalUSD
		}
		return a.Role < b.Role
	})
	for _, class := range []Class{ClassGeneration, ClassVerification, ClassOther} {
		usd := classTotals[class]
		if class == ClassOther && usd == 0 {
			continue
		}
		share := 0.0
		if all > 0 {
			share = round(usd/all*100, 1)
		}
		stats.Classes = append(stats.Classes, ClassCost{Class: class, TotalUSD: round(usd, 6), PerTicketUSD: round(usd/float64(tickets), 6), SharePct: share})
	}
	return stats
}

// median of values, nil when there are none.
func median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Sorted(slices.Values(values))
	mid := len(sorted) / 2
	m := sorted[mid]
	if len(sorted)%2 == 0 {
		m = (sorted[mid-1] + sorted[mid]) / 2
	}
	m = round(m, 2)
	return &m
}

func round(v float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(v*scale) / scale
}
