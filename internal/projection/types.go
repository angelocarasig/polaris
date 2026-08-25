package projection

import (
	"encoding/json"
	"time"

	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

// ProjectionVersion is a monotonic version derived from the last applied event ID.
type ProjectionVersion uint64

// ProjectionHash is the deterministic SHA-256 hash of serialized projection content.
type ProjectionHash string

// DeltaOperation is the operation type for a delta change.
type DeltaOperation string

const (
	DeltaOpSet    DeltaOperation = "set"
	DeltaOpDelete DeltaOperation = "delete"

	ordersFileName = "orders.json"
	stateFileName  = "state.json"
)

// ProjectionBundle is the complete set of external projected outputs.
type ProjectionBundle struct {
	OrdersProjection []OrderProjection    `json:"orders_projection"`
	StateMarker      statever.StateMarker `json:"state_marker"`
	SnapshotView     SnapshotView         `json:"snapshot_view"`
	Version          ProjectionVersion    `json:"version"`
	Hash             ProjectionHash       `json:"hash"`
	GeneratedAt      time.Time            `json:"generated_at"`
}

// OrderProjection is the projected view of an order in orders.json format.
type OrderProjection struct {
	ID        string            `json:"id"`
	Title     string            `json:"title,omitempty"`
	Plan      []string          `json:"plan,omitempty"`
	Rationale string            `json:"rationale,omitempty"`
	Stages    []StageProjection `json:"stages"`
	Status    string            `json:"status"`
	// Delivery is passed through unchanged from canonical state.
	Delivery *state.OrderDeliveryNode `json:"delivery,omitempty"`
	// Driver and Agents are passed through unchanged from canonical state.
	Driver *state.DriverNode `json:"driver"`
	Agents []state.AgentNode `json:"agents"`
}

// StageProjection is the projected view of a stage.
type StageProjection struct {
	TaskKey     string                     `json:"task_key,omitempty"`
	Prompt      string                     `json:"prompt,omitempty"`
	Skill       string                     `json:"skill,omitempty"`
	Provider    string                     `json:"provider"`
	Model       string                     `json:"model"`
	Runtime     string                     `json:"runtime,omitempty"`
	Status      string                     `json:"status"`
	Extra       map[string]json.RawMessage `json:"extra,omitempty"`
	ExtraPrompt string                     `json:"extra_prompt,omitempty"`
	Kind        string                     `json:"kind,omitempty"`
	ReviewRound int                        `json:"review_round,omitempty"`
	// StartedAt and CompletedAt come from the stage's last attempt.
	StartedAt   time.Time `json:"started_at,omitzero"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	// Note is the last attempt's error for a failed stage, or why a stage
	// in review was parked; empty otherwise.
	Note string `json:"note,omitempty"`
	// SessionID is the session of the stage's last attempt; empty for a
	// stage that never ran.
	SessionID string `json:"session_id,omitempty"`
	// SupersededBy is the index of the later stage that re-ran this one:
	// the same task in the same review round, after this stage ended
	// without finishing a run. That stage's row stands for both.
	SupersededBy *int `json:"superseded_by,omitempty"`
	// EarlierAttempts are the runs this stage's row folds in before its last
	// attempt: the attempts of the stages it superseded, then its own.
	EarlierAttempts []AttemptProjection `json:"earlier_attempts,omitempty"`
}

// AttemptProjection is one earlier run of a stage.
type AttemptProjection struct {
	AttemptID   string    `json:"attempt_id"`
	SessionID   string    `json:"session_id,omitempty"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"started_at,omitzero"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	Error       string    `json:"error,omitempty"`
}

// SnapshotView is the projected payload used by the snapshot API.
type SnapshotView struct {
	Orders         []OrderProjection `json:"orders"`
	ActiveOrderIDs []string          `json:"active_order_ids"`
	ActionNeeded   []string          `json:"action_needed"`
	Mode           string            `json:"mode"`
	ModeEpoch      uint64            `json:"mode_epoch"`
	SchemaVersion  int               `json:"schema_version"`
	LastEventID    string            `json:"last_event_id"`
	GeneratedAt    time.Time         `json:"generated_at"`
	// Simulators are the simulator leases and their queue.
	Simulators state.SimulatorPool `json:"simulators"`
}

// ProjectionDelta is an incremental websocket update between projection versions.
type ProjectionDelta struct {
	Version         ProjectionVersion `json:"version"`
	PreviousVersion ProjectionVersion `json:"previous_version"`
	Changes         []DeltaChange     `json:"changes"`
	Timestamp       time.Time         `json:"timestamp"`
}

// DeltaChange is one changed path in a projection delta.
type DeltaChange struct {
	Path  string          `json:"path"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value"`
}

// VersionCursor tracks a client's last seen projection version.
type VersionCursor struct {
	LastSeen ProjectionVersion `json:"last_seen"`
}

// NeedsBackfill reports whether the client missed one or more intermediate versions.
func (c VersionCursor) NeedsBackfill(current ProjectionVersion) bool {
	if current == c.LastSeen {
		return false
	}
	if current > c.LastSeen && current-c.LastSeen == 1 {
		return false
	}
	return true
}
