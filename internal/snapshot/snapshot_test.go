package snapshot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/mise"
)

func TestMapEventLinesPromptAction(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"tool":    "prompt",
		"action":  "prompt_injected",
		"message": "line one\nline two",
	})
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}

	lines := mapEventLines([]event.Event{
		{
			Type:      event.EventAction,
			Payload:   payload,
			Timestamp: time.Date(2026, 2, 23, 0, 0, 0, 0, time.UTC),
			SessionID: "cook-a",
		},
	})

	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
	if lines[0].Label != "Prompt" {
		t.Fatalf("label = %q, want Prompt", lines[0].Label)
	}
	if lines[0].Category != TraceFilterThink {
		t.Fatalf("category = %q, want %q", lines[0].Category, TraceFilterThink)
	}
	if lines[0].Body != "line one\nline two" {
		t.Fatalf("body = %q", lines[0].Body)
	}
}

func TestFormatActionToolTypes(t *testing.T) {
	cases := []struct {
		name      string
		payload   map[string]any
		wantLabel string
		wantBody  string
	}{
		{
			name:      "skill tool",
			payload:   map[string]any{"tool": "Skill", "summary": "schedule"},
			wantLabel: "Skill",
			wantBody:  "schedule",
		},
		{
			name:      "task tool",
			payload:   map[string]any{"tool": "Task", "summary": "spawn explorer"},
			wantLabel: "Task",
			wantBody:  "spawn explorer",
		},
		{
			name:      "read tool",
			payload:   map[string]any{"tool": "Read", "summary": "/path/to/file.go"},
			wantLabel: "Read",
			wantBody:  "/path/to/file.go",
		},
		{
			name:      "bash tool",
			payload:   map[string]any{"tool": "Bash", "summary": "go test ./..."},
			wantLabel: "Bash",
			wantBody:  "go test ./...",
		},
		{
			name:      "think",
			payload:   map[string]any{"tool": "Think", "summary": "analyzing the code"},
			wantLabel: "Think",
			wantBody:  "analyzing the code",
		},
		{
			name:      "prompt",
			payload:   map[string]any{"tool": "Prompt", "summary": "Work on item 15"},
			wantLabel: "Prompt",
			wantBody:  "Work on item 15",
		},
		{
			name:      "user steer message",
			payload:   map[string]any{"tool": "user", "summary": "focus on auth hardening"},
			wantLabel: "User",
			wantBody:  "focus on auth hardening",
		},
		{
			name:      "legacy message-only payload",
			payload:   map[string]any{"message": "Read /path/to/file"},
			wantLabel: "Think",
			wantBody:  "Read /path/to/file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.payload)
			label, body, _ := formatAction(raw)
			if label != tc.wantLabel {
				t.Errorf("label = %q, want %q", label, tc.wantLabel)
			}
			if body != tc.wantBody {
				t.Errorf("body = %q, want %q", body, tc.wantBody)
			}
		})
	}
}

func TestReadLoopEvents(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"order.dropped","at":"2026-02-24T10:00:00Z","payload":{"order_id":"item-1","reason":"skill old-skill no longer registered"}}
{"seq":2,"type":"registry.rebuilt","at":"2026-02-24T10:01:00Z","payload":{"added":["execute","verify"],"removed":["old-skill"]}}
{"seq":3,"type":"bootstrap.completed","at":"2026-02-24T10:02:00Z"}
{"seq":4,"type":"bootstrap.exhausted","at":"2026-02-24T10:03:00Z","payload":{"reason":"bootstrap exhausted after 3 attempts"}}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 4 {
		t.Fatalf("event count = %d, want 4", len(events))
	}

	// order.dropped
	if events[0].Category != "order_drop" {
		t.Errorf("event[0] category = %q, want order_drop", events[0].Category)
	}
	if events[0].Label != "Dropped" {
		t.Errorf("event[0] label = %q, want Dropped", events[0].Label)
	}
	if events[0].Body != "Dropped order item-1: skill old-skill no longer registered" {
		t.Errorf("event[0] body = %q", events[0].Body)
	}

	// registry.rebuilt
	if events[1].Category != "registry_rebuild" {
		t.Errorf("event[1] category = %q, want registry_rebuild", events[1].Category)
	}
	if events[1].Label != "Rebuild" {
		t.Errorf("event[1] label = %q, want Rebuild", events[1].Label)
	}
	wantRebuild := "Registry rebuilt — added: [execute verify], removed: [old-skill]"
	if events[1].Body != wantRebuild {
		t.Errorf("event[1] body = %q, want %q", events[1].Body, wantRebuild)
	}

	// bootstrap.completed
	if events[2].Category != "bootstrap" {
		t.Errorf("event[2] category = %q, want bootstrap", events[2].Category)
	}
	if events[2].Label != "Bootstrap" {
		t.Errorf("event[2] label = %q, want Bootstrap", events[2].Label)
	}
	if events[2].Body != "Bootstrap completed" {
		t.Errorf("event[2] body = %q", events[2].Body)
	}

	// bootstrap.exhausted
	if events[3].Category != "bootstrap" {
		t.Errorf("event[3] category = %q, want bootstrap", events[3].Category)
	}
	if events[3].Label != "Bootstrap" {
		t.Errorf("event[3] label = %q, want Bootstrap", events[3].Label)
	}
	if events[3].Body != "bootstrap exhausted after 3 attempts" {
		t.Errorf("event[3] body = %q", events[3].Body)
	}

	// All should have SessionID "loop"
	for i, ev := range events {
		if ev.SessionID != "loop" {
			t.Errorf("event[%d] session = %q, want loop", i, ev.SessionID)
		}
	}
}

func TestReadLoopEventsSkipsMalformed(t *testing.T) {
	dir := t.TempDir()
	ndjson := `not valid json
{"seq":1,"type":"order.dropped","at":"2026-02-24T10:00:00Z","payload":{"order_id":"item-1","reason":"skill gone no longer registered"}}
{broken
{"seq":2,"type":"bootstrap.completed","at":"2026-02-24T10:01:00Z"}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2 (malformed lines skipped)", len(events))
	}
	if events[0].Category != "order_drop" {
		t.Errorf("event[0] category = %q, want order_drop", events[0].Category)
	}
	if events[1].Category != "bootstrap" {
		t.Errorf("event[1] category = %q, want bootstrap", events[1].Category)
	}
}

func TestReadLoopEventsMissingFile(t *testing.T) {
	events := readLoopEvents(t.TempDir())
	if len(events) != 0 {
		t.Fatalf("event count = %d, want 0 for missing file", len(events))
	}
}

func TestReadLoopEventsDropWithoutReason(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"order.dropped","at":"2026-02-24T10:00:00Z","payload":{"order_id":"item-2"}}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 1 {
		t.Fatalf("event count = %d, want 1", len(events))
	}
	want := "Dropped order item-2"
	if events[0].Body != want {
		t.Errorf("body = %q, want %q", events[0].Body, want)
	}
}

func TestReadLoopEventsAgentOwnershipPrefix(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"promotion.failed","at":"2026-02-24T10:00:00Z","payload":{"reason":"invalid orders-next","failure":{"class":"agent_mistake","recoverability":"recoverable","owner":"scheduler_agent","scope":"system","cycle_class":"degrade-continue"}}}
{"seq":2,"type":"stage.failed","at":"2026-02-24T10:01:00Z","payload":{"order_id":"order-1","task_key":"quality","reason":"changes requested","failure":{"class":"agent_mistake","recoverability":"recoverable","owner":"cook_agent","scope":"order","cycle_class":"order-hard","order_class":"stage-terminal"}}}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}
	if events[0].Body != "[scheduler_agent] invalid orders-next" {
		t.Fatalf("event[0] body = %q", events[0].Body)
	}
	if events[1].Body != "[cook_agent] changes requested" {
		t.Fatalf("event[1] body = %q", events[1].Body)
	}
	if events[0].Failure == nil || events[0].Failure.Owner != "scheduler_agent" {
		t.Fatalf("event[0] failure = %#v", events[0].Failure)
	}
	if events[1].Failure == nil || events[1].Failure.Owner != "cook_agent" {
		t.Fatalf("event[1] failure = %#v", events[1].Failure)
	}
}

func TestReadLoopEventsBackendOwnerDoesNotPrefixBody(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"stage.failed","at":"2026-02-24T10:00:00Z","payload":{"order_id":"order-1","reason":"merge failed","failure":{"class":"backend_recoverable","recoverability":"recoverable","owner":"backend","scope":"order","cycle_class":"order-hard","order_class":"stage-terminal"}}}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 1 {
		t.Fatalf("event count = %d, want 1", len(events))
	}
	if events[0].Body != "merge failed" {
		t.Fatalf("event body = %q, want merge failed", events[0].Body)
	}
	if events[0].Failure == nil || events[0].Failure.Owner != "backend" {
		t.Fatalf("event failure = %#v", events[0].Failure)
	}
}

func TestReadLoopEventsUnknownTypeSkipped(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"unknown.event","at":"2026-02-24T10:00:00Z"}
{"seq":2,"type":"bootstrap.completed","at":"2026-02-24T10:01:00Z"}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 1 {
		t.Fatalf("event count = %d, want 1 (unknown type skipped)", len(events))
	}
	if events[0].Category != "bootstrap" {
		t.Errorf("event[0] category = %q, want bootstrap", events[0].Category)
	}
}

func TestSnapshotSerializationIncludesOrders(t *testing.T) {
	snap := Snapshot{
		UpdatedAt: time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC),
		LoopState: LoopStateRunning,
		Orders: []Order{
			{
				ID:        "o-1",
				Title:     "Test order",
				Plan:      []string{"plan step"},
				Rationale: "test",
				Stages: []Stage{
					{
						TaskKey:  "execute",
						Prompt:   "do it",
						Skill:    "execute",
						Provider: "claude",
						Model:    "claude-sonnet-5-5",
						Runtime:  "claude-code",
						Status:   "active",
						Extra:    map[string]json.RawMessage{"key": json.RawMessage(`"val"`)},
					},
				},
				Status: "active",
			},
		},
		ActiveOrderIDs: []string{"o-1"},
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Verify "orders" field exists (not "queue")
	if _, ok := parsed["orders"]; !ok {
		t.Fatal("serialized snapshot missing 'orders' field")
	}
	if _, ok := parsed["queue"]; ok {
		t.Fatal("serialized snapshot still has 'queue' field")
	}

	// Verify "active_order_ids" field exists (not "active_queue_ids")
	if _, ok := parsed["active_order_ids"]; !ok {
		t.Fatal("serialized snapshot missing 'active_order_ids' field")
	}
	if _, ok := parsed["active_queue_ids"]; ok {
		t.Fatal("serialized snapshot still has 'active_queue_ids' field")
	}

	// Roundtrip: unmarshal back to Snapshot
	var roundtrip Snapshot
	if err := json.Unmarshal(data, &roundtrip); err != nil {
		t.Fatalf("roundtrip unmarshal: %v", err)
	}
	if len(roundtrip.Orders) != 1 {
		t.Fatalf("roundtrip order count = %d", len(roundtrip.Orders))
	}
	order := roundtrip.Orders[0]
	if order.ID != "o-1" {
		t.Errorf("roundtrip order id = %q", order.ID)
	}
	if len(order.Stages) != 1 {
		t.Fatalf("roundtrip stage count = %d", len(order.Stages))
	}
	if order.Stages[0].Extra == nil {
		t.Fatal("roundtrip stage extra is nil")
	}
	if string(order.Stages[0].Extra["key"]) != `"val"` {
		t.Errorf("roundtrip stage extra[key] = %s", order.Stages[0].Extra["key"])
	}
	if len(roundtrip.ActiveOrderIDs) != 1 || roundtrip.ActiveOrderIDs[0] != "o-1" {
		t.Errorf("roundtrip active_order_ids = %v", roundtrip.ActiveOrderIDs)
	}
}

func TestLoopEventsMultipleDrops(t *testing.T) {
	dir := t.TempDir()
	ndjson := `{"seq":1,"type":"order.dropped","at":"2026-02-24T10:00:00Z","payload":{"order_id":"order-1","reason":"no stages resolve"}}
{"seq":2,"type":"order.dropped","at":"2026-02-24T10:01:00Z","payload":{"order_id":"order-2","reason":"skill removed"}}
`
	if err := os.WriteFile(filepath.Join(dir, "loop-events.ndjson"), []byte(ndjson), 0o644); err != nil {
		t.Fatalf("write loop-events: %v", err)
	}

	events := readLoopEvents(dir)
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}

	if events[0].Category != "order_drop" {
		t.Errorf("event[0] category = %q, want order_drop", events[0].Category)
	}
	if events[0].Body != "Dropped order order-1: no stages resolve" {
		t.Errorf("event[0] body = %q", events[0].Body)
	}
	if events[1].Category != "order_drop" {
		t.Errorf("event[1] category = %q, want order_drop", events[1].Category)
	}
	if events[1].Body != "Dropped order order-2: skill removed" {
		t.Errorf("event[1] body = %q", events[1].Body)
	}
}

func TestLoadSnapshotFromLoopState(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC)

	state := loop.LoopState{
		Status: "running",
		ActiveCooks: []loop.CookSummary{
			{
				SessionID:    "cook-a",
				OrderID:      "order-1",
				TaskKey:      "execute",
				Runtime:      "claude-code",
				Provider:     "claude",
				Model:        "claude-sonnet-5-5",
				WorktreeName: "order-1-0-execute",
				DisplayName:  "Cook Alpha",
				Status:       "running",
				TotalCostUSD: 1.23,
			},
		},
		RecentHistory: []mise.HistoryItem{
			{
				SessionID:   "cook-b",
				Status:      "completed",
				TaskKey:     "plan",
				CompletedAt: now.Add(-5 * time.Minute),
			},
		},
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{
				{
					ID:    "order-1",
					Title: "Test order",
					Stages: []projection.StageProjection{
						{TaskKey: "execute", Status: "running"},
					},
					Status: "active",
				},
			},
			ActiveOrderIDs: []string{"order-1"},
			ActionNeeded:   []string{"check order-1"},
			Mode:           "auto",
		},
		MaxConcurrency: 4,
	}

	snap, err := LoadSnapshot(dir, now, state)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}

	if snap.LoopState != "running" {
		t.Errorf("loop_state = %q, want running", snap.LoopState)
	}
	if len(snap.Active) != 1 {
		t.Fatalf("active count = %d, want 1", len(snap.Active))
	}
	if snap.Active[0].ID != "cook-a" {
		t.Errorf("active[0] id = %q", snap.Active[0].ID)
	}
	if snap.Active[0].DisplayName != "Cook Alpha" {
		t.Errorf("active[0] display_name = %q", snap.Active[0].DisplayName)
	}
	if snap.Active[0].WorktreeName != "order-1-0-execute" {
		t.Errorf("active[0] worktree_name = %q, want order-1-0-execute", snap.Active[0].WorktreeName)
	}
	if len(snap.Recent) != 1 {
		t.Fatalf("recent count = %d, want 1", len(snap.Recent))
	}
	if snap.Recent[0].ID != "cook-b" {
		t.Errorf("recent[0] id = %q", snap.Recent[0].ID)
	}
	if len(snap.Orders) != 1 {
		t.Fatalf("order count = %d, want 1", len(snap.Orders))
	}
	if snap.Orders[0].Stages[0].SessionID != "cook-a" {
		t.Errorf("stage session_id = %q, want cook-a", snap.Orders[0].Stages[0].SessionID)
	}
	if snap.TotalCostUSD != 1.23 {
		t.Errorf("total_cost = %f, want 1.23", snap.TotalCostUSD)
	}
	if snap.MaxConcurrency != 4 {
		t.Errorf("max_concurrency = %d, want 4", snap.MaxConcurrency)
	}
	if snap.Mode != "auto" {
		t.Errorf("mode = %q, want auto", snap.Mode)
	}
	if len(snap.ActiveOrderIDs) != 1 || snap.ActiveOrderIDs[0] != "order-1" {
		t.Errorf("active_order_ids = %v", snap.ActiveOrderIDs)
	}
	if len(snap.ActionNeeded) != 1 || snap.ActionNeeded[0] != "check order-1" {
		t.Errorf("action_needed = %v", snap.ActionNeeded)
	}
}

func TestLoadSnapshotPassesLinksThrough(t *testing.T) {
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	for _, links := range []loop.ProjectLinks{
		{TrackerURL: "https://linear.app/acme/team/ENG", RepoURL: "https://github.com/acme/app"},
		{},
	} {
		snap, err := LoadSnapshot(t.TempDir(), now, loop.LoopState{Status: "running", Links: links})
		if err != nil {
			t.Fatalf("LoadSnapshot: %v", err)
		}
		want := LinksView{TrackerURL: links.TrackerURL, RepoURL: links.RepoURL}
		if snap.Links != want {
			t.Errorf("links = %+v, want %+v", snap.Links, want)
		}
	}
}

func TestLoadSnapshotPassesDeliveryStateThrough(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	loopState := loop.LoopState{
		Status: "running",
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{
				{
					ID:     "order-d",
					Status: string(state.OrderInReview),
					Stages: []projection.StageProjection{
						{TaskKey: "execute", Status: "completed"},
						{TaskKey: "drive", Status: "completed", Kind: string(state.StageKindDrive), ReviewRound: 1},
					},
					Delivery: &state.OrderDeliveryNode{
						Branch:            "polaris/order-d",
						BaseSHA:           "base111",
						HeadSHA:           "head222",
						PRNumber:          42,
						PRURL:             "https://github.com/example/repo/pull/42",
						PRDraft:           true,
						ReviewRound:       1,
						ReviewRequestedAt: now,
						Tracker:           state.TrackerRef{Provider: "linear", ID: "uuid-1", Key: "POL-7", URL: "https://linear.app/x/POL-7"},
						LastExternalState: "Rework",
						LastExternalRound: 1,
						LastLandError:     "conflict",
						SyncPending:       true,
					},
				},
				{ID: "order-plain", Status: "active", Stages: []projection.StageProjection{{TaskKey: "execute", Status: "pending"}}},
				{ID: "order-parked", Status: "active", Stages: []projection.StageProjection{
					{TaskKey: "execute", Status: "review", Note: "blocked by stage message: needs a key"},
				}},
			},
		},
	}

	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if len(snap.Orders) != 3 {
		t.Fatalf("order count = %d, want 3", len(snap.Orders))
	}
	if note := snap.Orders[2].Stages[0].Note; note != "blocked by stage message: needs a key" {
		t.Errorf("parked stage note = %q, want the blocking message", note)
	}

	got := snap.Orders[0]
	if got.Status != "in_review" {
		t.Errorf("status = %q, want in_review", got.Status)
	}
	want := &DeliveryView{
		Branch:        "polaris/order-d",
		BaseSHA:       "base111",
		HeadSHA:       "head222",
		PR:            &PullRequestView{Number: 42, URL: "https://github.com/example/repo/pull/42", Draft: true},
		Issue:         &IssueView{Key: "POL-7", Title: "", State: "Rework", URL: "https://linear.app/x/POL-7", Provider: "linear"},
		ReviewRound:   1,
		LastLandError: "conflict",
		Proof:         []ProofView{},
	}
	if !reflect.DeepEqual(got.Delivery, want) {
		t.Errorf("delivery = %s, want %s", mustJSON(t, got.Delivery), mustJSON(t, want))
	}
	if got.Stages[1].Kind != "drive" || got.Stages[1].ReviewRound != 1 {
		t.Errorf("rework stage kind/round = %q/%d, want drive/1", got.Stages[1].Kind, got.Stages[1].ReviewRound)
	}

	plain := snap.Orders[1]
	if plain.Delivery != nil {
		t.Errorf("plain order delivery = %+v, want nil", plain.Delivery)
	}
	data, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal plain order: %v", err)
	}
	for _, field := range []string{`"delivery"`, `"kind"`, `"review_round"`, `"note"`} {
		if strings.Contains(string(data), field) {
			t.Errorf("plain order JSON must omit %s: %s", field, data)
		}
	}
}

func TestLoadSnapshotClearsCurrentActionAfterResultCost(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)

	writer, err := event.NewEventWriter(dir, "cook-a")
	if err != nil {
		t.Fatalf("new event writer: %v", err)
	}
	actionPayload, _ := json.Marshal(map[string]any{
		"tool":    "bash",
		"summary": "go test ./...",
	})
	costPayload, _ := json.Marshal(map[string]any{
		"tokens_in": 1234,
	})
	if err := writer.Append(context.Background(), event.Event{
		Type:      event.EventAction,
		Payload:   actionPayload,
		Timestamp: now.Add(-3 * time.Second),
		SessionID: "cook-a",
	}); err != nil {
		t.Fatalf("append action: %v", err)
	}
	if err := writer.Append(context.Background(), event.Event{
		Type:      event.EventCost,
		Payload:   costPayload,
		Timestamp: now.Add(-2 * time.Second),
		SessionID: "cook-a",
	}); err != nil {
		t.Fatalf("append cost: %v", err)
	}

	state := loop.LoopState{
		Status: "running",
		ActiveCooks: []loop.CookSummary{
			{
				SessionID:   "cook-a",
				OrderID:     "order-1",
				TaskKey:     "schedule",
				Runtime:     "claude-code",
				Provider:    "claude",
				Model:       "claude-sonnet-5-5",
				DisplayName: "Scheduler",
				Status:      "running",
			},
		},
	}

	snap, err := LoadSnapshot(dir, now, state)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if len(snap.Active) != 1 {
		t.Fatalf("active count = %d, want 1", len(snap.Active))
	}
	if snap.Active[0].CurrentAction != "" {
		t.Fatalf("current_action = %q, want empty after cost/result", snap.Active[0].CurrentAction)
	}
	if snap.Active[0].ContextWindowUsagePct <= 0 {
		t.Fatalf("context_window_usage_pct = %v, want > 0", snap.Active[0].ContextWindowUsagePct)
	}
}

func TestLoadSnapshotNilSlicesMarshalAsEmptyArrays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC)

	// All slice fields nil — simulates idle loop with no orders/cooks/reviews.
	state := loop.LoopState{Status: "idle"}

	snap, err := LoadSnapshot(dir, now, state)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	jsonStr := string(data)

	// None of the array fields should be null — they must be [].
	for _, field := range []string{
		"sessions", "active", "recent", "orders",
		"active_order_ids", "action_needed", "feed_events",
	} {
		needle := `"` + field + `":null`
		if strings.Contains(jsonStr, needle) {
			t.Errorf("%s is null in JSON, want []", field)
		}
	}
}

// Projected stage statuses are canonical. The order's active cook belongs to
// its dispatching, running or in-review stage; any other stage falls back to
// the session that completed it.
// TestLoadSnapshotStageSessionByCanonicalStatus links each stage to the
// session its canonical attempt records, so a restart, which empties the
// loop's recent history, keeps every finished stage's session. A live stage
// links the order's active cook, which it holds before its attempt does.
func TestLoadSnapshotStageSessionByCanonicalStatus(t *testing.T) {
	now := time.Date(2026, 2, 26, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		status  state.StageLifecycleStatus
		attempt string
		want    string
	}{
		{state.StageDispatching, "", "cook-live"},
		{state.StageRunning, "cook-live", "cook-live"},
		{state.StageReview, "cook-live", "cook-live"},
		{state.StageCompleted, "cook-done", "cook-done"},
		{state.StageFailed, "cook-failed", "cook-failed"},
		{state.StagePending, "", ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			loopState := loop.LoopState{
				Status: "running",
				ActiveCooks: []loop.CookSummary{
					{SessionID: "cook-live", OrderID: "order-1", TaskKey: "review", Status: "running"},
				},
				Projection: projection.SnapshotView{
					Orders: []projection.OrderProjection{{
						ID:     "order-1",
						Status: string(state.OrderActive),
						Stages: []projection.StageProjection{
							{TaskKey: "execute", Status: string(tt.status), SessionID: tt.attempt},
						},
					}},
				},
			}

			snap, err := LoadSnapshot(t.TempDir(), now, loopState)
			if err != nil {
				t.Fatalf("LoadSnapshot: %v", err)
			}
			if got := snap.Orders[0].Stages[0].SessionID; got != tt.want {
				t.Fatalf("stage session_id = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLoadSnapshotExposesDriverAndAgents shows each order's driver and its
// agents, with each agent's runs.
func TestLoadSnapshotExposesDriverAndAgents(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	at := now.Add(-10 * time.Minute)
	loopState := loop.LoopState{
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{
				ID:     "ALE-12",
				Status: string(state.OrderActive),
				Driver: &state.DriverNode{SessionID: "s-driver", Status: state.AgentRunning},
				Agents: []state.AgentNode{
					{
						ID: "tutor-1", Role: "teacher", Skill: "tutor", Model: "claude-opus-5-5", Effort: "medium",
						Status: state.AgentRunning, SessionID: "s-tutor", Worktree: "ale-12--tutor-1", Branch: "ale-12--tutor-1",
						BriefPath: "brief.md", ReportPath: "report.md", Goal: "zoom", RequestedAt: at, StartedAt: at, LastActivity: now,
						Attempts: []state.AttemptNode{{AttemptID: "ALE-12-agent-tutor-1-0", SessionID: "s-tutor", Status: state.AttemptRunning, StartedAt: at}},
					},
					{ID: "student-1", Role: "student", Skill: "learn", Model: "claude-haiku-5-5", Status: state.AgentQueued, SpawnedBy: "tutor-1", RequestedAt: at, LastActivity: at},
					{
						ID: "student-2", Role: "student", Skill: "learn", Model: "claude-haiku-5-5", Status: state.AgentStopped, RequestedAt: at, LastActivity: now,
						Attempts: []state.AttemptNode{
							{AttemptID: "ALE-12-agent-student-2-0", SessionID: "s-1", Status: state.AttemptFailed, StartedAt: at, CompletedAt: at, Error: "exit status 1"},
							{AttemptID: "ALE-12-agent-student-2-1", SessionID: "s-2", Status: state.AttemptCancelled, StartedAt: at, CompletedAt: now, Reason: "the driver stopped it"},
						},
					},
				},
			}},
		},
	}

	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	order := snap.Orders[0]
	if order.Driver == nil || *order.Driver != (DriverView{SessionID: "s-driver", Status: "running"}) {
		t.Fatalf("driver = %+v, want the running driver session", order.Driver)
	}
	want := []AgentView{
		{
			ID: "tutor-1", Role: "teacher", Skill: "tutor", Model: "claude-opus-5-5", Effort: "medium",
			Status: "running", SessionID: "s-tutor", Worktree: "ale-12--tutor-1", Branch: "ale-12--tutor-1",
			BriefPath: "brief.md", ReportPath: "report.md", Goal: "zoom", Criteria: []string{}, RequestedAt: at, StartedAt: at, LastActivity: now,
			Attempts: []StageAttempt{{AttemptID: "ALE-12-agent-tutor-1-0", SessionID: "s-tutor", Status: "running", StartedAt: at}},
			Visits:   []time.Time{at},
		},
		{ID: "student-1", Role: "student", Skill: "learn", Model: "claude-haiku-5-5", Status: "queued", Criteria: []string{}, SpawnedBy: "tutor-1", RequestedAt: at, LastActivity: at, Visits: []time.Time{at}},
		{
			ID: "student-2", Role: "student", Skill: "learn", Model: "claude-haiku-5-5", Status: "stopped", Criteria: []string{}, RequestedAt: at, LastActivity: now,
			Attempts: []StageAttempt{
				{AttemptID: "ALE-12-agent-student-2-0", SessionID: "s-1", Status: "failed", StartedAt: at, CompletedAt: at, Error: "exit status 1"},
				{AttemptID: "ALE-12-agent-student-2-1", SessionID: "s-2", Status: "cancelled", StartedAt: at, CompletedAt: now, Reason: "the driver stopped it"},
			},
			Visits: []time.Time{at},
		},
	}
	if !reflect.DeepEqual(order.Agents, want) {
		t.Fatalf("agents = %+v, want %+v", order.Agents, want)
	}

	// An order without agents shows an empty list, never null.
	loopState.Projection.Orders[0].Agents = nil
	loopState.Projection.Orders[0].Driver = nil
	snap, err = LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if snap.Orders[0].Agents == nil || snap.Orders[0].Driver != nil {
		t.Fatalf("order = %+v, want no driver and an empty agent list", snap.Orders[0])
	}
}

// TestLoadSnapshotListsTheHandoverFiles lists each order's handover
// documents: the driver's plan, then each of the order's agents' brief and
// report, in request order. Other files in the order's folder (the driver's
// log among them), and folders of agents the order does not have, are left
// out.
func TestLoadSnapshotListsTheHandoverFiles(t *testing.T) {
	runtimeDir := t.TempDir()
	orderDir := filepath.Join(runtimeDir, "orders", "ALE-12")
	files := map[string]string{
		"plan.md":                    "# plan",
		"log.md":                     "- decided",
		"watch.json":                 "{}",
		"agents/tutor-1/brief.md":    "# brief",
		"agents/student-1/brief.md":  "# brief",
		"agents/student-1/report.md": "# report, longer",
		"agents/student-1/notes.txt": "scratch",
		"agents/stray-1/brief.md":    "# not an agent of the order",
	}
	for name, content := range files {
		path := filepath.Join(orderDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	loopState := loop.LoopState{Projection: projection.SnapshotView{Orders: []projection.OrderProjection{
		{ID: "ALE-12", Status: string(state.OrderActive), Agents: []state.AgentNode{{ID: "tutor-1"}, {ID: "student-1"}}},
		{ID: "ALE-13", Status: string(state.OrderActive)},
	}}}
	snap, err := LoadSnapshot(runtimeDir, time.Now(), loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	var got []string
	for _, f := range snap.Orders[0].Handover {
		if f.UpdatedAt.IsZero() || f.Bytes == 0 {
			t.Errorf("%s has no time or size: %+v", f.Path, f)
		}
		got = append(got, f.Kind+":"+f.AgentID+":"+f.Path)
	}
	want := []string{
		"plan::orders/ALE-12/plan.md",
		"brief:tutor-1:orders/ALE-12/agents/tutor-1/brief.md",
		"brief:student-1:orders/ALE-12/agents/student-1/brief.md",
		"report:student-1:orders/ALE-12/agents/student-1/report.md",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("handover = %q\nwant %q", got, want)
	}
	if snap.Orders[1].Handover == nil || len(snap.Orders[1].Handover) != 0 {
		t.Fatalf("order without handover files = %+v, want an empty list", snap.Orders[1].Handover)
	}
}

// TestHandoverListingIsCapped lists at most maxHandoverFiles documents,
// keeping the plan and the newest agents' files.
func TestHandoverListingIsCapped(t *testing.T) {
	runtimeDir := t.TempDir()
	orderDir := filepath.Join(runtimeDir, "orders", "ALE-12")
	write := func(name string) {
		path := filepath.Join(orderDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("plan.md")
	var agents []state.AgentNode
	for i := range maxHandoverFiles {
		id := fmt.Sprintf("student-%d", i+1)
		agents = append(agents, state.AgentNode{ID: id})
		write("agents/" + id + "/brief.md")
		write("agents/" + id + "/report.md")
	}
	files := handoverFiles(runtimeDir, "ALE-12", agents)
	if len(files) != maxHandoverFiles {
		t.Fatalf("%d handover files, want the cap of %d", len(files), maxHandoverFiles)
	}
	if files[0].Kind != "plan" {
		t.Fatalf("first file = %+v, want the plan", files[0])
	}
	newest := agents[len(agents)-1].ID
	if last := files[len(files)-1]; last.AgentID != newest || last.Kind != "report" {
		t.Fatalf("last file = %+v, want the newest agent %s's report", last, newest)
	}
	// 49 agent files fit: the cap cuts the oldest kept agent's brief before
	// its report.
	if second := files[1]; second.AgentID != "student-26" || second.Kind != "report" {
		t.Fatalf("first agent file = %+v, want student-26's report", second)
	}
}

// TestLoadSnapshotShowsSimulatorLeases lists the leases and the queue, each
// with a line a person reads, such as "ALE-12/pilot-1 waiting, behind
// ALE-9/pilot-1".
func TestLoadSnapshotShowsSimulatorLeases(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	at := now.Add(-10 * time.Minute)
	loopState := loop.LoopState{Projection: projection.SnapshotView{Simulators: state.SimulatorPool{Capacity: 1, Leases: []state.SimLease{
		{LeaseID: "sim-7", OrderID: "ALE-9", AgentID: "pilot-1", Name: "polaris-ALE-9-pilot-1", Status: state.SimHeld, UDID: "U1", RequestedAt: at, GrantedAt: at},
		{LeaseID: "sim-8", OrderID: "ALE-11", TaskKey: "verify-ios", Name: "polaris-ALE-11-verify-ios", Status: state.SimFailed, Error: "only 12.0 GB free", RequestedAt: at, GrantedAt: at},
		{LeaseID: "sim-9", OrderID: "ALE-12", AgentID: "pilot-1", Name: "polaris-ALE-12-pilot-1", Status: state.SimWaiting, RequestedAt: now},
	}}}}

	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	want := SimulatorsView{Capacity: 1, Leases: []SimLeaseView{
		{LeaseID: "sim-7", OrderID: "ALE-9", Holder: "pilot-1", Name: "polaris-ALE-9-pilot-1", Status: "held", UDID: "U1",
			RequestedAt: at, GrantedAt: at, Summary: "ALE-9/pilot-1 holds polaris-ALE-9-pilot-1"},
		{LeaseID: "sim-8", OrderID: "ALE-11", Holder: "verify-ios", Name: "polaris-ALE-11-verify-ios", Status: "failed", Error: "only 12.0 GB free",
			RequestedAt: at, GrantedAt: at, Summary: "ALE-11/verify-ios failed to get a simulator: only 12.0 GB free"},
		{LeaseID: "sim-9", OrderID: "ALE-12", Holder: "pilot-1", Name: "polaris-ALE-12-pilot-1", Status: "waiting", Behind: "ALE-9/pilot-1",
			RequestedAt: now, Summary: "ALE-12/pilot-1 waiting, behind ALE-9/pilot-1"},
	}}
	if !reflect.DeepEqual(snap.Simulators, want) {
		t.Fatalf("simulators = %+v\nwant %+v", snap.Simulators, want)
	}

	// No leases is an empty list, never null.
	snap, err = LoadSnapshot(t.TempDir(), now, loop.LoopState{})
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if snap.Simulators.Leases == nil {
		t.Fatal("simulators.leases = null, want []")
	}
}

// TestLoadSnapshotPassesStageHistoryThrough keeps the projection's record of
// a re-run stage: the stage it folds into and the earlier attempts it holds.
func TestLoadSnapshotPassesStageHistoryThrough(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	retry := 1
	loopState := loop.LoopState{
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{
				ID:     "ALE-9",
				Status: string(state.OrderInReview),
				Stages: []projection.StageProjection{
					{TaskKey: "verify-ios", Status: string(state.StageFailed), SessionID: "s-failed", SupersededBy: &retry},
					{TaskKey: "verify-ios", Status: string(state.StageCompleted), SessionID: "s-retry", EarlierAttempts: []projection.AttemptProjection{
						{AttemptID: "a-0", SessionID: "s-failed", Status: string(state.AttemptFailed), StartedAt: now, CompletedAt: now.Add(time.Minute), Error: "commit stage failed"},
					}},
				},
			}},
		},
	}

	snap, err := LoadSnapshot(t.TempDir(), now, loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	stages := snap.Orders[0].Stages
	if stages[0].SupersededBy == nil || *stages[0].SupersededBy != 1 {
		t.Fatalf("failed stage superseded_by = %v, want 1", stages[0].SupersededBy)
	}
	want := []StageAttempt{{AttemptID: "a-0", SessionID: "s-failed", Status: "failed", StartedAt: now, CompletedAt: now.Add(time.Minute), Error: "commit stage failed"}}
	if !reflect.DeepEqual(stages[1].EarlierAttempts, want) {
		t.Fatalf("retry earlier attempts = %+v, want %+v", stages[1].EarlierAttempts, want)
	}
}
