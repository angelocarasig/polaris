package reducer

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

func issueCreateEvent(id ingest.EventID, payload map[string]any) ingest.StateEvent {
	return mustStateEvent(id, ingest.EventIssueCreateRequested, payload, fixtureTime())
}

func TestIssueCreateRequestedPlansTrackerCreate(t *testing.T) {
	start := state.State{Orders: map[string]state.OrderNode{}}
	next, effects, err := Reduce(start, issueCreateEvent(7, map[string]any{
		"request_id":  "web-1",
		"title":       " Add\ndark mode ",
		"description": "Follow the system.",
		"labels":      []string{"ui", "UI"},
		"priority":    2,
	}))
	if err != nil {
		t.Fatalf("Reduce: %v", err)
	}
	if len(effects) != 1 {
		t.Fatalf("effects = %#v, want one", effects)
	}
	effect := effects[0]
	if effect.Type != EffectTrackerCreate || effect.EffectID != "create:web-1" {
		t.Fatalf("effect = %s %s, want tracker_create create:web-1", effect.Type, effect.EffectID)
	}
	var payload TrackerCreatePayload
	if err := json.Unmarshal(effect.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	want := tracker.CreateInput{RequestID: "web-1", Title: "Add dark mode", Description: "Follow the system.", Labels: []string{"ui"}, Priority: 2}
	if !reflect.DeepEqual(payload, want) {
		t.Fatalf("payload = %#v, want %#v", payload, want)
	}
	// The payload has no order_id: the effect runs apart from every order.
	var raw map[string]any
	_ = json.Unmarshal(effect.Payload, &raw)
	if _, ok := raw["order_id"]; ok {
		t.Fatalf("payload has order_id: %s", effect.Payload)
	}
	if next.LastEventID != "7" || len(next.Orders) != 0 {
		t.Fatalf("state = %#v, want only LastEventID 7", next)
	}
}

func TestIssueCreateRequestedIgnoresInvalid(t *testing.T) {
	tests := map[string]map[string]any{
		"no request id": {"title": "t"},
		"empty title":   {"request_id": "web-1", "title": "  "},
		"bad priority":  {"request_id": "web-1", "title": "t", "priority": 9},
	}
	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			start := state.State{Orders: map[string]state.OrderNode{}}
			next, effects, err := Reduce(start, issueCreateEvent(7, payload))
			if err != nil || len(effects) != 0 || !reflect.DeepEqual(next, start) {
				t.Fatalf("Reduce = %#v, %#v, %v; want no change", next, effects, err)
			}
		})
	}
}

// A repeated request plans the same effect ID, which the ledger already
// holds, so it files nothing new.
func TestIssueCreateRepeatKeepsOneLedgerRecord(t *testing.T) {
	ledger := NewEffectLedger()
	start := state.State{Orders: map[string]state.OrderNode{}}
	for id := ingest.EventID(1); id <= 2; id++ {
		_, effects, err := Reduce(start, issueCreateEvent(id, map[string]any{"request_id": "web-1", "title": "t"}))
		if err != nil {
			t.Fatal(err)
		}
		for _, effect := range effects {
			ledger.Record(effect)
		}
	}
	if n := len(ledger.All()); n != 1 {
		t.Fatalf("ledger records = %d, want 1", n)
	}
}
