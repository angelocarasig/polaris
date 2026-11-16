package reducer

import (
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// newDriveReviewSequence is newReviewSequence for a drive order held with
// no PR: one drive stage, run by session s-drive, which said order ready.
func newDriveReviewSequence(t *testing.T) *reviewSequence {
	t.Helper()
	s := newReviewSequence(t)
	order := s.order()
	order.Stages = []state.StageNode{{
		StageIndex: 0, TaskKey: "drive", Skill: "drive", Kind: state.StageKindDrive, Status: state.StageCompleted,
		Attempts: []state.AttemptNode{{AttemptID: deliveryOrderID + "-0-attempt-0", SessionID: "s-drive", Status: state.AttemptCompleted}},
	}}
	order.Delivery.PRNumber = 0
	order.Delivery.HoldPR = true
	order.Driver = &state.DriverNode{SessionID: "s-drive", Status: state.AgentDone}
	s.state.Orders[deliveryOrderID] = order
	s.track()
	return s
}

// TestDriverParkedAndEnded opens the ready driver for review and closes it
// when its session ends, also once the order is done; any other session,
// or a driver not ready, is not opened.
func TestDriverParkedAndEnded(t *testing.T) {
	s := newDriveReviewSequence(t)
	s.applyIgnored(ingest.EventDriverParked, map[string]any{"order_id": deliveryOrderID, "session_id": "s-other"})
	s.apply(ingest.EventDriverParked, map[string]any{"order_id": deliveryOrderID, "session_id": "s-drive"})
	if !s.order().Driver.Open {
		t.Fatal("driver not open after driver_parked")
	}
	order := s.order()
	order.Status = state.OrderCancelled
	s.state.Orders[deliveryOrderID] = order
	s.apply(ingest.EventDriverEnded, map[string]any{"order_id": deliveryOrderID, "session_id": "s-drive"})
	if s.order().Driver.Open {
		t.Fatal("driver still open after driver_ended")
	}
	s.applyIgnored(ingest.EventDriverParked, map[string]any{"order_id": deliveryOrderID, "session_id": "s-drive"})
}

// TestReviewSteeredStartsANewRound sends a held order in review back to
// work on a steer: a new drive stage carrying it, the next round, and the
// issue to In Progress. The kept driver taking the stage runs again, not
// ready until it says so.
func TestReviewSteeredStartsANewRound(t *testing.T) {
	s := newDriveReviewSequence(t)
	s.apply(ingest.EventReviewSteered, map[string]any{"order_id": deliveryOrderID, "round": 0, "message": "Rename the label to Zoom"})
	order := s.order()
	if order.Status != state.OrderActive || order.Delivery.ReviewRound != 1 || len(order.Stages) != 2 {
		t.Fatalf("order after the steer = %s round %d with %d stages, want active in round 1 with a new stage", order.Status, order.Delivery.ReviewRound, len(order.Stages))
	}
	stage := order.Stages[1]
	if stage.Kind != state.StageKindDrive || stage.Status != state.StagePending || stage.ReviewRound != 1 ||
		!strings.HasPrefix(stage.ExtraPrompt, "steer in review · round 1 · ") || !strings.Contains(stage.ExtraPrompt, "Rename the label to Zoom") {
		t.Fatalf("new stage = %+v, want a pending drive stage for round 1 carrying the steer", stage)
	}
	transitions := 0
	for _, effect := range s.effects {
		if effect.Type == EffectTrackerTransition {
			transitions++
			if !strings.Contains(string(effect.Payload), string(tracker.IssueInProgress)) {
				t.Fatalf("tracker transition %s, want In Progress", effect.Payload)
			}
		}
	}
	if transitions != 1 {
		t.Fatalf("effects %+v, want one move to In Progress", s.effects)
	}

	s.apply(ingest.EventDispatchCompleted, map[string]any{
		"order_id": deliveryOrderID, "stage_index": 1, "attempt_id": deliveryOrderID + "-1-attempt-0", "session_id": "s-drive",
	})
	order = s.order()
	if order.Driver.Status != state.AgentRunning || order.DriverReady() {
		t.Fatalf("driver on its next round = %+v (ready %v), want it running and not ready", order.Driver, order.DriverReady())
	}
}

// TestReviewSteeredIgnored changes nothing for a steer of an earlier round,
// an empty one, or one while the reviewer's close stands.
func TestReviewSteeredIgnored(t *testing.T) {
	s := newDriveReviewSequence(t)
	s.applyIgnored(ingest.EventReviewSteered, map[string]any{"order_id": deliveryOrderID, "round": 3, "message": "late"})
	s.applyIgnored(ingest.EventReviewSteered, map[string]any{"order_id": deliveryOrderID, "round": 0, "message": " "})
	order := s.order()
	order.Delivery.ReviewAction = state.ReviewActionRequest{Action: state.ReviewActionClose, Round: 0}
	s.state.Orders[deliveryOrderID] = order
	s.applyIgnored(ingest.EventReviewSteered, map[string]any{"order_id": deliveryOrderID, "round": 0, "message": "one more"})
}

// TestIssueDoneExternal completes an order in review with no PR whose
// issue was marked done, keeping its branch; with a PR, its merge decides.
func TestIssueDoneExternal(t *testing.T) {
	s := newDriveReviewSequence(t)
	s.apply(ingest.EventIssueDoneExternal, map[string]any{"order_id": deliveryOrderID})
	if status := s.order().Status; status != state.OrderCompleted {
		t.Fatalf("order with its issue done = %s, want completed", status)
	}
	for _, effect := range s.effects {
		if effect.Type == EffectDeleteBranch {
			t.Fatal("issue done deleted the order's branch")
		}
	}

	published := newReviewSequence(t)
	published.applyIgnored(ingest.EventIssueDoneExternal, map[string]any{"order_id": deliveryOrderID})
}
