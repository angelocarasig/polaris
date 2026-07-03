package mise

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/tracker/linear"
)

func TestBuilderBuildWritesMiseJSON(t *testing.T) {
	projectDir := t.TempDir()
	if err := os.MkdirAll(paths.New(projectDir).State, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}

	tickets := []event.Ticket{{
		Target:     "42",
		TargetType: event.TicketTargetBacklogItem,
		CookID:     "cook-a",
		Status:     event.TicketStatusActive,
		ClaimedAt:  time.Date(2026, 2, 22, 16, 0, 0, 0, time.UTC),
	}}
	ticketBytes, _ := json.Marshal(tickets)
	if err := os.WriteFile(filepath.Join(paths.New(projectDir).State, "tickets.json"), ticketBytes, 0o644); err != nil {
		t.Fatalf("write tickets: %v", err)
	}

	tr := &fakeTracker{issues: []tracker.Issue{
		{Key: "42", Title: "Fix login", State: tracker.IssueTodo},
		{Key: "43", Title: "Done item", State: tracker.IssueDone},
		{Key: "44", Title: "Cancelled item", State: tracker.IssueCancelled},
	}}

	builder := NewBuilder(projectDir, config.DefaultConfig(), tr)
	builder.now = func() time.Time { return time.Date(2026, 2, 22, 16, 1, 0, 0, time.UTC) }

	brief, warnings, _, err := builder.Build(context.Background(), ActiveSummary{
		Total:     1,
		ByTaskKey: map[string]int{"execute": 1},
		ByStatus:  map[string]int{"active": 1},
		ByRuntime: map[string]int{"process": 1},
	}, []HistoryItem{{
		SessionID:   "cook-a",
		OrderID:     "42",
		TaskKey:     "execute",
		Status:      "completed",
		DurationS:   80,
		CompletedAt: time.Date(2026, 2, 22, 16, 0, 0, 0, time.UTC),
	}})
	if err != nil {
		t.Fatalf("build mise: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %#v", warnings)
	}
	if len(brief.Backlog) != 1 {
		t.Fatalf("backlog count = %d", len(brief.Backlog))
	}
	if brief.Backlog[0].Key != "42" {
		t.Fatalf("backlog id = %q", brief.Backlog[0].Key)
	}
	if brief.ActiveSummary.Total != 1 {
		t.Fatalf("active summary total = %d", brief.ActiveSummary.Total)
	}
	if len(brief.Tickets) != 1 {
		t.Fatalf("tickets count = %d", len(brief.Tickets))
	}

	misePath := filepath.Join(paths.New(projectDir).State, "mise.json")
	if _, err := os.Stat(misePath); err != nil {
		t.Fatalf("mise.json not written: %v", err)
	}

	// Second build with identical inputs should skip the write.
	firstInfo, _ := os.Stat(misePath)
	firstMod := firstInfo.ModTime()

	// Advance the clock so GeneratedAt differs, but content is the same.
	builder.now = func() time.Time { return time.Date(2026, 2, 22, 16, 2, 0, 0, time.UTC) }
	_, _, _, err = builder.Build(context.Background(), ActiveSummary{
		Total:     1,
		ByTaskKey: map[string]int{"execute": 1},
		ByStatus:  map[string]int{"active": 1},
		ByRuntime: map[string]int{"process": 1},
	}, []HistoryItem{{
		SessionID:   "cook-a",
		OrderID:     "42",
		TaskKey:     "execute",
		Status:      "completed",
		DurationS:   80,
		CompletedAt: time.Date(2026, 2, 22, 16, 0, 0, 0, time.UTC),
	}})
	if err != nil {
		t.Fatalf("second build: %v", err)
	}

	secondInfo, _ := os.Stat(misePath)
	if secondInfo.ModTime() != firstMod {
		t.Fatal("mise.json rewritten despite no content change")
	}
}

func TestBuilderTrackerErrorFailsBuild(t *testing.T) {
	builder := NewBuilder(t.TempDir(), config.DefaultConfig(), &fakeTracker{err: tracker.ErrUnauthorized})
	_, _, _, err := builder.Build(context.Background(), ActiveSummary{}, nil)
	if !errors.Is(err, tracker.ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestBuilderKeepsLastBacklogWhenTrackerUnavailable(t *testing.T) {
	failures := []error{
		tracker.ErrRateLimited{RetryAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)},
		&linear.UnavailableError{RetryAt: time.Date(2026, 11, 29, 12, 0, 30, 0, time.UTC), Err: errors.New("linear returned HTTP 502")},
	}
	for _, failure := range failures {
		t.Run(fmt.Sprintf("%T", failure), func(t *testing.T) {
			issues := []tracker.Issue{{Key: "7", Title: "x", State: tracker.IssueTodo}}
			tr := &fakeTracker{issues: issues}
			builder := NewBuilder(t.TempDir(), config.DefaultConfig(), tr)
			if _, _, _, err := builder.Build(context.Background(), ActiveSummary{}, nil); err != nil {
				t.Fatalf("first build: %v", err)
			}

			tr.issues, tr.err = nil, failure
			brief, warnings, changed, err := builder.Build(context.Background(), ActiveSummary{}, nil)
			if err != nil {
				t.Fatalf("build with tracker down: %v", err)
			}
			if !reflect.DeepEqual(brief.Backlog, issues) {
				t.Fatalf("backlog = %#v, want the last known %#v", brief.Backlog, issues)
			}
			if changed {
				t.Fatal("mise reported changed: the warning must not churn mise content")
			}
			want := "tracker unavailable: " + failure.Error() + "; using last known backlog"
			if !reflect.DeepEqual(warnings, []string{want}) {
				t.Fatalf("warnings = %#v, want %q", warnings, want)
			}
		})
	}
}

func TestBuilderFallsBackToPreviousMiseBacklog(t *testing.T) {
	projectDir := t.TempDir()
	issues := []tracker.Issue{{Key: "9", Title: "from disk", State: tracker.IssueTodo}}
	first := NewBuilder(projectDir, config.DefaultConfig(), &fakeTracker{issues: issues})
	if _, _, _, err := first.Build(context.Background(), ActiveSummary{}, nil); err != nil {
		t.Fatalf("first build: %v", err)
	}

	// A new process whose first read fails reads the backlog mise.json kept.
	restarted := NewBuilder(projectDir, config.DefaultConfig(), &fakeTracker{err: tracker.ErrRateLimited{}})
	brief, warnings, _, err := restarted.Build(context.Background(), ActiveSummary{}, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(brief.Backlog) != 1 || brief.Backlog[0].Key != "9" || len(warnings) != 1 {
		t.Fatalf("backlog = %#v warnings = %#v, want issue 9 and one warning", brief.Backlog, warnings)
	}

	empty := NewBuilder(t.TempDir(), config.DefaultConfig(), &fakeTracker{err: tracker.ErrRateLimited{}})
	brief, _, _, err = empty.Build(context.Background(), ActiveSummary{}, nil)
	if err != nil || len(brief.Backlog) != 0 {
		t.Fatalf("build with no history = %#v, %v; want an empty backlog", brief.Backlog, err)
	}
}

func TestBuilderWritesBacklogIssueJSON(t *testing.T) {
	projectDir := t.TempDir()
	tr := &fakeTracker{issues: []tracker.Issue{{
		Key:            "12",
		ID:             "12",
		Title:          "Tracker interface",
		State:          tracker.IssueRework,
		StateChangedAt: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC),
		Labels:         []string{"infra"},
		Plan:           ".polaris/brain/plans/120-delivery-model/overview.md",
		Meta:           map[string]string{"section": "Delivery"},
	}}}
	builder := NewBuilder(projectDir, config.DefaultConfig(), tr)
	if _, _, _, err := builder.Build(context.Background(), ActiveSummary{}, nil); err != nil {
		t.Fatalf("build mise: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(paths.New(projectDir).State, "mise.json"))
	if err != nil {
		t.Fatalf("read mise.json: %v", err)
	}
	var raw struct {
		Backlog []map[string]any `json:"backlog"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse mise.json: %v", err)
	}
	if len(raw.Backlog) != 1 {
		t.Fatalf("backlog = %#v, want one issue", raw.Backlog)
	}
	got := raw.Backlog[0]
	want := map[string]any{
		"id":         "12",
		"tracker_id": "12",
		"title":      "Tracker interface",
		"state":      "rework",
		"labels":     []any{"infra"},
		"plan":       ".polaris/brain/plans/120-delivery-model/overview.md",
		"meta":       map[string]any{"section": "Delivery"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("backlog issue JSON\n got: %#v\nwant: %#v", got, want)
	}
}

type fakeTracker struct {
	issues []tracker.Issue
	err    error
}

func (f *fakeTracker) ListEligible(context.Context) ([]tracker.Issue, error) {
	return f.issues, f.err
}

func (f *fakeTracker) Get(context.Context, []string) ([]tracker.Issue, error) {
	return f.issues, f.err
}

func (f *fakeTracker) Transition(context.Context, tracker.Ref, tracker.IssueState) error {
	return f.err
}

func (f *fakeTracker) UpsertWorkpad(context.Context, tracker.Ref, string) error { return f.err }

func (f *fakeTracker) AttachLink(context.Context, tracker.Ref, string, string) error { return f.err }

func (f *fakeTracker) Create(context.Context, tracker.CreateInput) (tracker.Issue, error) {
	return tracker.Issue{}, f.err
}

func TestReadRecentEventsWatermark(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")

	// Write events: seq 1 (stage.completed), seq 2 (schedule.completed watermark),
	// seq 3 (stage.completed), seq 4 (order.completed).
	lines := []string{
		`{"seq":1,"type":"stage.completed","at":"2026-02-22T16:00:00Z","payload":{"order_id":"a","task_key":"execute"}}`,
		`{"seq":2,"type":"schedule.completed","at":"2026-02-22T16:01:00Z","payload":{"session_id":"s1"}}`,
		`{"seq":3,"type":"stage.completed","at":"2026-02-22T16:02:00Z","payload":{"order_id":"b","task_key":"review"}}`,
		`{"seq":4,"type":"order.completed","at":"2026-02-22T16:03:00Z","payload":{"order_id":"b"}}`,
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write events: %v", err)
	}

	events := readRecentEvents(dir)

	// Watermark is seq 2 (schedule.completed). Events 3 and 4 should be returned.
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if events[0].Seq != 3 {
		t.Fatalf("first event seq = %d, want 3", events[0].Seq)
	}
	if events[0].Type != "stage.completed" {
		t.Fatalf("first event type = %q, want stage.completed", events[0].Type)
	}
	if events[1].Seq != 4 {
		t.Fatalf("second event seq = %d, want 4", events[1].Seq)
	}
}

func TestReadRecentEventsEmptyFile(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")
	if err := os.WriteFile(eventsPath, []byte{}, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	if len(events) != 0 {
		t.Fatalf("got %d events, want 0", len(events))
	}
}

func TestReadRecentEventsMissingFile(t *testing.T) {
	events := readRecentEvents(t.TempDir())
	if len(events) != 0 {
		t.Fatalf("got %d events, want 0", len(events))
	}
}

func TestReadRecentEventsMalformedLines(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")
	lines := []string{
		`not valid json`,
		`{"seq":1,"type":"stage.completed","at":"2026-02-22T16:00:00Z","payload":{"order_id":"a","task_key":"execute"}}`,
		`{broken`,
		`{"seq":2,"type":"order.completed","at":"2026-02-22T16:01:00Z","payload":{"order_id":"a"}}`,
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	// No watermark, so both valid events are returned. Malformed lines skipped.
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
}

func TestReadRecentEventsCap(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")

	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf(`{"seq":%d,"type":"stage.completed","at":"2026-02-22T16:00:00Z","payload":{"order_id":"o%d","task_key":"execute"}}`, i, i))
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	if len(events) != maxRecentEvents {
		t.Fatalf("got %d events, want %d (capped)", len(events), maxRecentEvents)
	}
	// Should be the most recent 50.
	if events[0].Seq != 11 {
		t.Fatalf("first event seq = %d, want 11", events[0].Seq)
	}
}

func TestReadRecentEventsSummary(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")
	lines := []string{
		`{"seq":1,"type":"stage.completed","at":"2026-02-22T16:00:00Z","payload":{"order_id":"42","task_key":"execute"}}`,
		`{"seq":2,"type":"order.failed","at":"2026-02-22T16:01:00Z","payload":{"order_id":"43","reason":"quality rejected"}}`,
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if events[0].Summary != "execute stage completed for 42" {
		t.Fatalf("summary[0] = %q", events[0].Summary)
	}
	if events[1].Summary != "order 43 failed: quality rejected" {
		t.Fatalf("summary[1] = %q", events[1].Summary)
	}
}

func TestReadRecentEventsSummaryIncludesOwnerForAgentMistake(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")
	lines := []string{
		`{"seq":1,"type":"promotion.failed","at":"2026-02-22T16:00:00Z","payload":{"reason":"invalid orders-next","failure":{"class":"agent_mistake","recoverability":"recoverable","owner":"scheduler_agent","scope":"system","cycle_class":"degrade-continue"}}}`,
		`{"seq":2,"type":"order.failed","at":"2026-02-22T16:01:00Z","payload":{"order_id":"43","reason":"changes requested","failure":{"class":"agent_mistake","recoverability":"recoverable","owner":"cook_agent","scope":"order","cycle_class":"order-hard","order_class":"stage-terminal"}}}`,
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if events[0].Summary != "[scheduler_agent] orders-next rejected: invalid orders-next" {
		t.Fatalf("summary[0] = %q", events[0].Summary)
	}
	if events[1].Summary != "[cook_agent] order 43 failed: changes requested" {
		t.Fatalf("summary[1] = %q", events[1].Summary)
	}
}

func TestReadRecentEventsSummaryDoesNotPrefixBackendOwner(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "loop-events.ndjson")
	lines := []string{
		`{"seq":1,"type":"order.failed","at":"2026-02-22T16:00:00Z","payload":{"order_id":"43","reason":"merge failed","failure":{"class":"backend_recoverable","recoverability":"recoverable","owner":"backend","scope":"order","cycle_class":"order-hard","order_class":"stage-terminal"}}}`,
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	events := readRecentEvents(dir)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if events[0].Summary != "order 43 failed: merge failed" {
		t.Fatalf("summary[0] = %q", events[0].Summary)
	}
}
