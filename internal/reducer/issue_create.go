package reducer

import (
	"fmt"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// IssueCreateRequestedPayload is the payload of an issue_create_requested
// event: {request_id, title, description, labels, priority}.
type IssueCreateRequestedPayload = tracker.CreateInput

// TrackerCreatePayload is the payload of a tracker_create effect: the
// normalized issue to file. It has no order_id, so it runs independently of
// every order's effects.
type TrackerCreatePayload = tracker.CreateInput

// TrackerCreateEffectID is the effect ID of the tracker_create effect for a
// create request. One request files at most one issue: a repeated request
// plans an effect the ledger already holds.
func TrackerCreateEffectID(requestID string) string {
	return "create:" + requestID
}

// reduceIssueCreateRequested plans filing the requested issue. Canonical
// state does not change beyond the event ID: the issue reaches the backlog,
// and then an order, through the tracker on the next sync. A request with no
// request ID or input the tracker would refuse plans nothing; the control
// handler rejects both before emitting the event.
func reduceIssueCreateRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload IssueCreateRequestedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce issue_create_requested: %w", err)
	}
	input, err := tracker.NormalizeCreate(payload)
	if err != nil || input.RequestID == "" {
		return current, nil, nil
	}
	effect, err := makeEffect(event, 0, EffectTrackerCreate, TrackerCreatePayload(input))
	if err != nil {
		return current, nil, fmt.Errorf("reduce issue_create_requested: %w", err)
	}
	effect.EffectID = TrackerCreateEffectID(input.RequestID)
	return withLastEventID(current, event), []Effect{effect}, nil
}
