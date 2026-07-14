package reducer

import (
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// withLiveAttempts gives the order's stage at index two more live attempts:
// the adopted attempt a restart adds for a session that is still running,
// and one still launching. Events name only the original attempt.
func withLiveAttempts(current state.State, index int) state.State {
	order := current.Orders[deliveryOrderID]
	stage := order.Stages[index]
	stage.Attempts = append(stage.Attempts,
		state.AttemptNode{AttemptID: "adopted-session", SessionID: "session", Status: state.AttemptRunning},
		state.AttemptNode{AttemptID: "attempt-launching", Status: state.AttemptLaunching},
	)
	order.Stages[index] = stage
	current.Orders[deliveryOrderID] = order
	return current
}

// TestTerminalStageSettlesEveryAttempt checks that each event which finishes
// a stage finalizes all of that stage's live attempts, not only the one the
// event names. Gate 53's order 1 left its adopted land attempt running after
// the land stage failed, and order 3 left its land attempt running after
// pr_merged closed the stage.
func TestTerminalStageSettlesEveryAttempt(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	upstream := func(status state.OrderLifecycleStatus) state.State {
		current := deliveryState(status, 7)
		order := current.Orders[deliveryOrderID]
		order.Delivery.BaseSHA = "0000000000000000000000000000000000000000"
		current.Orders[deliveryOrderID] = order
		return current
	}
	tests := []struct {
		name    string
		current state.State
		stage   int
		event   ingest.EventType
		payload map[string]any
		want    state.AttemptStatus
	}{
		{
			name: "stage_completed", current: deliveryState(state.OrderActive, 7), stage: 0,
			event: ingest.EventStageCompleted, payload: map[string]any{"attempt_id": "attempt-a", "head_sha": "new-head"},
			want: state.AttemptCompleted,
		},
		{
			name: "stage_failed", current: deliveryState(state.OrderActive, 7), stage: 0,
			event: ingest.EventStageFailed, payload: map[string]any{"attempt_id": "attempt-a", "error": "boom"},
			want: state.AttemptFailed,
		},
		{
			name: "land stage_failed", current: deliveryState(state.OrderLanding, 7), stage: 1,
			event: ingest.EventStageFailed, payload: map[string]any{"attempt_id": "attempt-b", "land_outcome": "unaddressed_comments"},
			want: state.AttemptFailed,
		},
		{
			name: "pr_merged", current: deliveryState(state.OrderLanding, 7), stage: 1,
			event: ingest.EventPRMerged, payload: map[string]any{"pr_number": 7, "merge_sha": "m"},
			want: state.AttemptCompleted,
		},
		{
			name: "pr_closed", current: deliveryState(state.OrderActive, 7), stage: 0,
			event: ingest.EventPRClosed, payload: map[string]any{"pr_number": 7},
			want: state.AttemptCancelled,
		},
		{
			name: "issue_cancelled_external", current: deliveryState(state.OrderActive, 7), stage: 0,
			event: ingest.EventIssueCancelledExternal, payload: map[string]any{},
			want: state.AttemptCancelled,
		},
		{
			name: "order_cancelled", current: deliveryState(state.OrderActive, 7), stage: 0,
			event: ingest.EventOrderCancelled, payload: map[string]any{"reason": "control"},
			want: state.AttemptCancelled,
		},
		{
			name: "landed upstream", current: upstream(state.OrderActive), stage: 0,
			event: ingest.EventStageCompleted, payload: map[string]any{"attempt_id": "attempt-a", "head_sha": sha, "base_sha": sha},
			want: state.AttemptCompleted,
		},
		{
			name: "land landed upstream", current: upstream(state.OrderLanding), stage: 1,
			event: ingest.EventStageFailed, payload: map[string]any{"attempt_id": "attempt-b", "head_sha": sha, "base_sha": sha},
			want: state.AttemptFailed,
		},
	}
	at := fixtureTime().Add(time.Minute)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := map[string]any{"order_id": deliveryOrderID, "stage_index": tt.stage}
			for k, v := range tt.payload {
				payload[k] = v
			}
			next, _, err := Reduce(withLiveAttempts(tt.current, tt.stage), mustStateEvent(11, tt.event, payload, at))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			stage := next.Orders[deliveryOrderID].Stages[tt.stage]
			if !stage.Status.IsTerminal() {
				t.Fatalf("stage = %q, want terminal", stage.Status)
			}
			if len(stage.Attempts) != 3 {
				t.Fatalf("attempts = %+v, want 3", stage.Attempts)
			}
			for _, attempt := range stage.Attempts {
				if attempt.Status != tt.want || !attempt.CompletedAt.Equal(at) {
					t.Fatalf("attempt %s = %q completed %v, want %q at %v", attempt.AttemptID, attempt.Status, attempt.CompletedAt, tt.want, at)
				}
			}
			if err := next.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
		})
	}
}

// TestSettleKeepsFinishedAttempts checks that settling leaves an attempt
// that already finished as it was.
func TestSettleKeepsFinishedAttempts(t *testing.T) {
	done := fixtureTime()
	stage := state.StageNode{Status: state.StageSkipped, Attempts: []state.AttemptNode{
		{AttemptID: "failed", Status: state.AttemptFailed, CompletedAt: done, Error: "land: ci_failed"},
		{AttemptID: "running", Status: state.AttemptRunning},
	}}
	settleStageAttempts(&stage, done.Add(time.Hour))
	if got := stage.Attempts[0]; got.Status != state.AttemptFailed || !got.CompletedAt.Equal(done) || got.Error != "land: ci_failed" {
		t.Fatalf("finished attempt changed: %+v", got)
	}
	if got := stage.Attempts[1].Status; got != state.AttemptCancelled {
		t.Fatalf("live attempt = %q, want cancelled", got)
	}
}
