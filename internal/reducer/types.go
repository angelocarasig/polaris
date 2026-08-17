package reducer

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// Reducer is a pure state-transition function.
//
// It must never perform side effects. It only transforms state and emits
// declarative effects for external executors.
type Reducer func(state.State, ingest.StateEvent) (state.State, []Effect, error)

// EffectType identifies the side effect to execute after a state transition.
type EffectType string

const (
	// EffectDispatch dispatches/launches a session.
	// STUB: concrete launch semantics depend on Phase 4 two-phase launch.
	EffectDispatch EffectType = "dispatch"

	// EffectWriteProjection writes projection files from canonical state.
	EffectWriteProjection EffectType = "write_projection"

	// EffectAck emits acknowledgements for committed outcomes.
	EffectAck EffectType = "ack"

	// EffectCleanup cleans up worktrees/resources.
	EffectCleanup EffectType = "cleanup"

	// EffectPublishPR pushes an order branch and opens or updates its PR.
	EffectPublishPR EffectType = "publish_pr"

	// EffectOpenDraftPR pushes an order branch and opens its draft PR after
	// the first stage commit.
	EffectOpenDraftPR EffectType = "open_draft_pr"

	// EffectPushBranch pushes new stage commits to an order's open PR.
	EffectPushBranch EffectType = "push_branch"

	// EffectGitHubPRComment posts a Polaris comment on an order's PR.
	EffectGitHubPRComment EffectType = "github_pr_comment"

	// EffectDeleteBranch deletes a finished order's branch and worktree.
	EffectDeleteBranch EffectType = "delete_branch"

	// EffectGitHubClosePR closes an order's PR on GitHub.
	EffectGitHubClosePR EffectType = "github_close_pr"

	// EffectRebaseOrder rebases an order branch onto a new main head and
	// pushes it.
	EffectRebaseOrder EffectType = "rebase_order"

	// EffectTrackerTransition moves an order's tracker issue to a new state.
	EffectTrackerTransition EffectType = "tracker_transition"

	// EffectTrackerWorkpad replaces the workpad comment on an order's
	// tracker issue.
	EffectTrackerWorkpad EffectType = "tracker_workpad"

	// EffectTrackerLink attaches an order's PR link to its tracker issue.
	EffectTrackerLink EffectType = "tracker_link"

	// EffectTrackerCreate files a new tracker issue. It belongs to no order.
	EffectTrackerCreate EffectType = "tracker_create"

	// EffectAgentWorktree prepares a sub-branch agent's worktree off its
	// order branch, before EffectAgentSpawn.
	EffectAgentWorktree EffectType = "agent_worktree"

	// EffectAgentSpawn starts a queued agent's session. The loop keeps the
	// session's handle to steer, stop and watch it, so it performs this
	// itself, as it does EffectDispatch.
	EffectAgentSpawn EffectType = "agent_spawn"

	// EffectNoopTest is a test-only effect kind. No production handler is
	// registered for it; tests register one to exercise the executor.
	EffectNoopTest EffectType = "noop_test"
)

// IsLegacyEffectType reports whether effectType is one the loop already
// performs imperatively. The ledger records these as done-deferred and the
// effect executor never runs them.
func IsLegacyEffectType(effectType EffectType) bool {
	switch effectType {
	case EffectDispatch, EffectWriteProjection, EffectAck, EffectCleanup,
		EffectAgentWorktree, EffectAgentSpawn:
		return true
	default:
		return false
	}
}

// Effect is a side effect planned by the reducer.
type Effect struct {
	EffectID  string          `json:"effect_id"`
	Type      EffectType      `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// EffectResultStatus is the terminal outcome of effect execution.
type EffectResultStatus string

const (
	EffectResultCompleted EffectResultStatus = "completed"
	EffectResultFailed    EffectResultStatus = "failed"
	EffectResultCancelled EffectResultStatus = "cancelled"
	EffectResultDeferred  EffectResultStatus = "deferred"
)

// EffectResult records one execution outcome for an effect.
type EffectResult struct {
	EffectID  string             `json:"effect_id"`
	Status    EffectResultStatus `json:"status"`
	Error     string             `json:"error"`
	Timestamp time.Time          `json:"timestamp"`
	// Payload is the handler's result payload for a completed effect.
	Payload json.RawMessage `json:"payload,omitempty"`
}

// EffectLedgerStatus tracks effect lifecycle in durable state.
type EffectLedgerStatus string

const (
	EffectLedgerPending EffectLedgerStatus = "pending"
	EffectLedgerRunning EffectLedgerStatus = "running"
	EffectLedgerDone    EffectLedgerStatus = "done"
	EffectLedgerFailed  EffectLedgerStatus = "failed"
)

// EffectLedgerRecord stores the lifecycle state for one effect.
type EffectLedgerRecord struct {
	EffectID string             `json:"effect_id"`
	Effect   Effect             `json:"effect"`
	Status   EffectLedgerStatus `json:"status"`
	Attempts int                `json:"attempts"`
	// Deferrals counts attempts refused by a backoff outside the effect
	// (a tracker rate limit or outage). They are not counted in Attempts.
	Deferrals     int       `json:"deferrals"`
	LastAttemptAt time.Time `json:"last_attempt_at"`
	// RetryAt, when set on a pending record, is the earliest time the
	// executor may start the next attempt.
	RetryAt time.Time     `json:"retry_at"`
	Result  *EffectResult `json:"result"`
}

func effectIDForEvent(eventID ingest.EventID, effectIndex int) string {
	return fmt.Sprintf("event-%d-effect-%d", eventID, effectIndex)
}

func makeEffect(event ingest.StateEvent, effectIndex int, effectType EffectType, payload any) (Effect, error) {
	raw, err := rawJSON(payload)
	if err != nil {
		return Effect{}, err
	}
	return Effect{
		EffectID:  effectIDForEvent(event.ID, effectIndex),
		Type:      effectType,
		Payload:   raw,
		CreatedAt: event.Timestamp,
	}, nil
}

func rawJSON(payload any) (json.RawMessage, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("effect payload encoding failed: %v", err)
	}
	return json.RawMessage(data), nil
}
