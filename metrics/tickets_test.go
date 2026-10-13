package metrics

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/state"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func attempt(session, start, end string) state.AttemptNode {
	return state.AttemptNode{SessionID: session, Status: state.AttemptCompleted, StartedAt: at(start), CompletedAt: at(end)}
}

func tracked(key string) *state.OrderDeliveryNode {
	return &state.OrderDeliveryNode{Branch: "polaris/" + key, Tracker: state.TrackerRef{Provider: "linear", Key: key}}
}

// ticketState is canonical state with one order per outcome, plus an
// infrastructure order and a plain order that are not tickets.
func ticketState() state.State {
	closed := tracked("ALE-3")
	closed.PRNumber = 5
	return state.State{Orders: map[string]state.OrderNode{
		"ALE-1": {
			OrderID: "ALE-1", Status: state.OrderCompleted, CreatedAt: at("2026-10-01T00:00:00Z"), Delivery: tracked("ALE-1"),
			Stages: []state.StageNode{
				{Kind: state.StageKindDrive, Attempts: []state.AttemptNode{attempt("s-a-drive", "2026-10-01T00:10:00Z", "2026-10-02T00:00:00Z")}},
				{Kind: state.StageKindLand, Attempts: []state.AttemptNode{attempt("s-a-land", "2026-10-02T23:00:00Z", "2026-10-03T00:00:00Z")}},
			},
			Agents: []state.AgentNode{
				{ID: "student-1", Role: "student", Attempts: []state.AttemptNode{
					attempt("s-a-stu", "2026-10-01T01:00:00Z", "2026-10-01T02:00:00Z"),
					attempt("s-a-stu2", "2026-10-01T02:00:00Z", "2026-10-01T03:00:00Z"),
				}},
				{ID: "reviewer-1", Role: "reviewer", Attempts: []state.AttemptNode{attempt("s-a-rev", "2026-10-01T04:00:00Z", "2026-10-01T05:00:00Z")}},
			},
		},
		"ALE-2": {
			OrderID: "ALE-2", Status: state.OrderCompleted, CreatedAt: at("2026-11-01T00:00:00Z"), Delivery: tracked("ALE-2"),
			Stages: []state.StageNode{{Kind: state.StageKindDrive, Attempts: []state.AttemptNode{attempt("s-b-drive", "2026-11-01T00:00:00Z", "2026-11-01T12:00:00Z")}}},
		},
		"ALE-3": {OrderID: "ALE-3", Status: state.OrderCancelled, Delivery: closed},
		"ALE-4": {OrderID: "ALE-4", Status: state.OrderCancelled, Delivery: tracked("ALE-4")},
		"ALE-5": {OrderID: "ALE-5", Status: state.OrderFailed, Delivery: tracked("ALE-5")},
		"ALE-6": {OrderID: "ALE-6", Status: state.OrderInReview, Delivery: tracked("ALE-6")},
		"ALE-7": {OrderID: "ALE-7", Status: state.OrderLanding, Delivery: tracked("ALE-7")},
		"ALE-8": {OrderID: "ALE-8", Status: state.OrderActive, Delivery: tracked("ALE-8")},
		"infra-types": {
			OrderID: "infra-types", Status: state.OrderCompleted, Delivery: &state.OrderDeliveryNode{Branch: "polaris/infra-types"},
			Stages: []state.StageNode{{Kind: state.StageKindDrive, Attempts: []state.AttemptNode{attempt("s-infra", "2026-10-01T00:00:00Z", "2026-10-01T01:00:00Z")}}},
		},
		"meditate-1": {OrderID: "meditate-1", Status: state.OrderCompleted},
	}}
}

var ticketCosts = SessionCosts{
	"s-a-drive": 2.0, "s-a-land": 0.5, "s-a-stu": 1.0, "s-a-stu2": 0.25, "s-a-rev": 1.5,
	"s-b-drive": 1.0, "s-infra": 9.0,
}

// TestTicketsByOutcome sorts every tracked delivery order into one outcome:
// merged, closed (a PR closed unmerged), cancelled, failed, in review
// (review or landing) and in progress. Other orders are not tickets.
func TestTicketsByOutcome(t *testing.T) {
	got := Tickets(ticketState(), ticketCosts, []string{"2026-10", "2026-11"})
	want := []OutcomeCount{
		{Outcome: OutcomeMerged, Count: 2},
		{Outcome: OutcomeClosed, Count: 1},
		{Outcome: OutcomeCancelled, Count: 1},
		{Outcome: OutcomeFailed, Count: 1},
		{Outcome: OutcomeInReview, Count: 2},
		{Outcome: OutcomeInProgress, Count: 1},
	}
	if !reflect.DeepEqual(got.Outcomes, want) {
		t.Fatalf("outcomes = %+v\nwant %+v", got.Outcomes, want)
	}
}

// TestMedianTicketTime times each merged ticket from its order's creation
// to the end of its last run, overall and by the month it merged.
func TestMedianTicketTime(t *testing.T) {
	got := Tickets(ticketState(), ticketCosts, []string{"2026-09", "2026-10", "2026-11"})
	if got.MedianHours == nil || *got.MedianHours != 30 {
		t.Fatalf("median = %v, want 30h (48h and 12h)", got.MedianHours)
	}
	want := []MonthMedian{
		{Month: "2026-09", Tickets: 0, MedianHours: nil},
		{Month: "2026-10", Tickets: 1, MedianHours: ptr(48)},
		{Month: "2026-11", Tickets: 1, MedianHours: ptr(12)},
	}
	if !reflect.DeepEqual(got.Monthly, want) {
		t.Fatalf("monthly = %+v\nwant %+v", got.Monthly, want)
	}
}

// TestCostPerTicketByRole adds up each merged ticket's sessions by the role
// that ran them (the drive stage is the driver, a land stage is land), and
// splits the cost into generation and verification.
func TestCostPerTicketByRole(t *testing.T) {
	got := Tickets(ticketState(), ticketCosts, []string{"2026-10", "2026-11"}).Cost
	if got.Tickets != 2 {
		t.Fatalf("tickets = %d, want the 2 merged ones", got.Tickets)
	}
	wantRoles := []RoleCost{
		{Role: "driver", Class: ClassGeneration, TotalUSD: 3, PerTicketUSD: 1.5},
		{Role: "student", Class: ClassGeneration, TotalUSD: 1.25, PerTicketUSD: 0.625},
		{Role: "reviewer", Class: ClassVerification, TotalUSD: 1.5, PerTicketUSD: 0.75},
		{Role: "land", Class: ClassVerification, TotalUSD: 0.5, PerTicketUSD: 0.25},
	}
	if !reflect.DeepEqual(got.Roles, wantRoles) {
		t.Fatalf("roles = %+v\nwant %+v", got.Roles, wantRoles)
	}
	wantClasses := []ClassCost{
		{Class: ClassGeneration, TotalUSD: 4.25, PerTicketUSD: 2.125, SharePct: 68},
		{Class: ClassVerification, TotalUSD: 2, PerTicketUSD: 1, SharePct: 32},
	}
	if !reflect.DeepEqual(got.Classes, wantClasses) {
		t.Fatalf("classes = %+v\nwant %+v", got.Classes, wantClasses)
	}
}

// TestTicketFiguresKeepToTheWindow times and prices only the tickets that
// merged within the report's months, as the revert rate counts only its
// commits, so every headline figure covers the same window. Outcomes still
// count every ticket.
func TestTicketFiguresKeepToTheWindow(t *testing.T) {
	got := Tickets(ticketState(), ticketCosts, []string{"2026-11"})
	if got.MedianHours == nil || *got.MedianHours != 12 {
		t.Fatalf("median = %v, want 12h: only ALE-2 merged in November", deref(got.MedianHours))
	}
	if got.Cost.Tickets != 1 || len(got.Cost.Roles) != 1 || got.Cost.Roles[0] != (RoleCost{Role: "driver", Class: ClassGeneration, TotalUSD: 1, PerTicketUSD: 1}) {
		t.Fatalf("cost = %+v, want only ALE-2's driver", got.Cost)
	}
	if got.Outcomes[0] != (OutcomeCount{Outcome: OutcomeMerged, Count: 2}) {
		t.Fatalf("outcomes = %+v, want both merged tickets counted", got.Outcomes)
	}
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// TestRoleClasses names which roles generate the change and which verify it.
func TestRoleClasses(t *testing.T) {
	for role, want := range map[string]Class{
		"driver": ClassGeneration, "gatherer": ClassGeneration, "teacher": ClassGeneration, "student": ClassGeneration, "scribe": ClassGeneration, "resolve": ClassGeneration,
		"reviewer": ClassVerification, "auditor": ClassVerification, "tester": ClassVerification, "pilot": ClassVerification,
		"profiler": ClassVerification, "chronicler": ClassVerification, "land": ClassVerification,
		"astrologer": ClassOther,
	} {
		if got := RoleClass(role); got != want {
			t.Errorf("RoleClass(%q) = %q, want %q", role, got, want)
		}
	}
}

// TestReadSessionCosts reads each session's total cost from its meta.json.
func TestReadSessionCosts(t *testing.T) {
	dir := t.TempDir()
	for id, meta := range map[string]string{
		"s-1": `{"session_id":"s-1","total_cost_usd":1.25}`,
		"s-2": `{"session_id":"s-2","total_cost_usd":0}`,
		"s-3": `not json`,
	} {
		if err := os.MkdirAll(filepath.Join(dir, "sessions", id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sessions", id, "meta.json"), []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReadSessionCosts(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := (SessionCosts{"s-1": 1.25, "s-2": 0}); !reflect.DeepEqual(got, want) {
		t.Fatalf("costs = %v, want %v (an unreadable meta.json is skipped)", got, want)
	}
}

func ptr(f float64) *float64 { return &f }
