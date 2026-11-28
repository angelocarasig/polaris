package state

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/statever"
)

// OrderLifecycleStatus is the lifecycle status of an order.
type OrderLifecycleStatus string

const (
	OrderPending   OrderLifecycleStatus = "pending"
	OrderActive    OrderLifecycleStatus = "active"
	OrderCompleted OrderLifecycleStatus = "completed"
	OrderFailed    OrderLifecycleStatus = "failed"
	OrderCancelled OrderLifecycleStatus = "cancelled"
	// OrderInReview means every stage finished and the order's PR waits for
	// a tracker approval or rework decision. Neither terminal nor failed.
	OrderInReview OrderLifecycleStatus = "in_review"
	// OrderLanding means the order was approved and its land stage merges
	// the PR. Neither terminal nor failed.
	OrderLanding OrderLifecycleStatus = "landing"
)

// StageLifecycleStatus is the lifecycle status of a stage within an order.
type StageLifecycleStatus string

const (
	StagePending     StageLifecycleStatus = "pending"
	StageDispatching StageLifecycleStatus = "dispatching"
	StageRunning     StageLifecycleStatus = "running"
	StageReview      StageLifecycleStatus = "review"
	StageCompleted   StageLifecycleStatus = "completed"
	StageFailed      StageLifecycleStatus = "failed"
	StageSkipped     StageLifecycleStatus = "skipped"
	StageCancelled   StageLifecycleStatus = "cancelled"
)

// AttemptStatus is the lifecycle status of a dispatch attempt.
type AttemptStatus string

const (
	AttemptLaunching AttemptStatus = "launching"
	AttemptRunning   AttemptStatus = "running"
	AttemptCompleted AttemptStatus = "completed"
	AttemptFailed    AttemptStatus = "failed"
	AttemptCancelled AttemptStatus = "cancelled"
)

// RunMode controls how the loop processes orders.
type RunMode string

const (
	RunModeAuto       RunMode = "auto"
	RunModeSupervised RunMode = "supervised"
	RunModeManual     RunMode = "manual"
)

// ModeEpoch is a monotonic counter incremented on every mode transition.
// Compatible with mode.ModeEpoch for use across package boundaries.
type ModeEpoch uint64

// ModeTransitionRecord tracks a single mode change for audit purposes.
// Compatible with mode.ModeTransitionRecord for use across package boundaries.
type ModeTransitionRecord struct {
	FromMode    RunMode   `json:"from_mode"`
	ToMode      RunMode   `json:"to_mode"`
	Epoch       ModeEpoch `json:"epoch"`
	RequestedBy string    `json:"requested_by"`
	Reason      string    `json:"reason"`
	AppliedAt   time.Time `json:"applied_at"`
}

// MaxModeTransitionHistory is the number of recent transitions retained.
const MaxModeTransitionHistory = 50

// State is the top-level canonical backend state. All loop scheduling
// decisions derive from this single model.
type State struct {
	Orders          map[string]OrderNode   `json:"orders"`
	ActionNeeded    []string               `json:"action_needed"`
	Mode            RunMode                `json:"mode"`
	ModeEpoch       ModeEpoch              `json:"mode_epoch"`
	ModeTransitions []ModeTransitionRecord `json:"mode_transitions"`
	SchemaVersion   statever.SchemaVersion `json:"schema_version"`
	LastEventID     string                 `json:"last_event_id"`
	// MainHeadSHA is the last head of the delivery base branch (main) seen
	// on the remote. Delivery orders are rebased when it moves.
	MainHeadSHA string `json:"main_head_sha"`
	// AgentSessions maps each session an agent has run to its order and
	// agent, so a session's result or steer finds its agent.
	AgentSessions map[string]AgentRef `json:"agent_sessions"`
	// Simulators are the leases on clones of the golden simulator, shared
	// by every order.
	Simulators SimulatorPool `json:"simulators"`
}

// OrderNode represents an order's canonical state.
type OrderNode struct {
	OrderID   string               `json:"order_id"`
	Sequence  int                  `json:"sequence"`
	Title     string               `json:"title"`
	Plan      []string             `json:"plan"`
	Rationale string               `json:"rationale"`
	Status    OrderLifecycleStatus `json:"status"`
	Stages    []StageNode          `json:"stages"`
	CreatedAt time.Time            `json:"created_at"`
	UpdatedAt time.Time            `json:"updated_at"`
	Metadata  map[string]string    `json:"metadata"`
	// Delivery is set for orders delivered as a PR; nil otherwise.
	Delivery *OrderDeliveryNode `json:"delivery,omitempty"`
	// Driver is the session that owns the order and runs its agents; nil
	// until one starts.
	Driver *DriverNode `json:"driver"`
	// Agents are the role agents run for the order, in request order.
	Agents []AgentNode `json:"agents"`
}

// HasDeliveryWork reports an order with a branch or a PR: work that
// removing or replacing the order would lose track of. Such an order is
// never archived, dropped or recreated fresh.
func (o OrderNode) HasDeliveryWork() bool {
	return o.Delivery != nil && (strings.TrimSpace(o.Delivery.Branch) != "" || o.Delivery.PRNumber > 0)
}

// StageNode represents a stage within an order.
type StageNode struct {
	StageIndex  int                        `json:"stage_index"`
	TaskKey     string                     `json:"task_key"`
	Prompt      string                     `json:"prompt"`
	Skill       string                     `json:"skill"`
	Provider    string                     `json:"provider"`
	Model       string                     `json:"model"`
	Runtime     string                     `json:"runtime"`
	Status      StageLifecycleStatus       `json:"status"`
	Extra       map[string]json.RawMessage `json:"extra,omitempty"`
	ExtraPrompt string                     `json:"extra_prompt"`
	Attempts    []AttemptNode              `json:"attempts"`
	// Kind is the stage's delivery role; empty means StageKindWork.
	Kind StageKind `json:"kind,omitempty"`
	// ReviewRound is the review round in which the stage was appended
	// (0 for the original pipeline, and for stages delivery added before
	// the first rework).
	ReviewRound int `json:"review_round,omitempty"`
	// Synthesized marks a stage delivery added to the scheduler's pipeline:
	// land, resolve, a rework, a proof clone, a re-prove or a drive
	// re-prove. The scheduler's own stages are not.
	Synthesized bool `json:"synthesized"`
}

// AttemptNode represents a dispatch attempt for a stage.
type AttemptNode struct {
	AttemptID    string        `json:"attempt_id"`
	SessionID    string        `json:"session_id"`
	Status       AttemptStatus `json:"status"`
	StartedAt    time.Time     `json:"started_at"`
	CompletedAt  time.Time     `json:"completed_at"`
	ExitCode     *int          `json:"exit_code"`
	WorktreeName string        `json:"worktree_name"`
	Error        string        `json:"error"`
	// Reason is why a review attempt parked its stage for a human: the
	// park-review prompt, or the stage message that blocked advancing.
	Reason string `json:"reason,omitempty"`
}

// IsTerminal reports whether the order status is terminal
// (no further transitions expected).
func (s OrderLifecycleStatus) IsTerminal() bool {
	switch s {
	case OrderCompleted, OrderFailed, OrderCancelled:
		return true
	}
	return false
}

// IsDone reports whether the order is done: completed or cancelled, as its
// tracker issue's done or cancelled state, a merged PR or a close makes
// it. A failed order is terminal but not done.
func (s OrderLifecycleStatus) IsDone() bool {
	return s == OrderCompleted || s == OrderCancelled
}

// IsTerminal reports whether the stage status is terminal
// (no further transitions expected).
func (s StageLifecycleStatus) IsTerminal() bool {
	switch s {
	case StageCompleted, StageFailed, StageSkipped, StageCancelled:
		return true
	}
	return false
}

// IsBusy reports whether the stage is in an active/busy state.
// Busy and terminal are distinct categories — StagePending is NOT busy.
func (s StageLifecycleStatus) IsBusy() bool {
	switch s {
	case StageDispatching, StageRunning, StageReview:
		return true
	}
	return false
}

// Clone returns a deep copy of the State. Mutations to the clone do not
// affect the original.
func (s State) Clone() State {
	out := s

	// Deep-copy mode transitions slice.
	if s.ModeTransitions != nil {
		transitionsCopy := make([]ModeTransitionRecord, len(s.ModeTransitions))
		copy(transitionsCopy, s.ModeTransitions)
		out.ModeTransitions = transitionsCopy
	}

	if s.ActionNeeded != nil {
		actionNeededCopy := make([]string, len(s.ActionNeeded))
		copy(actionNeededCopy, s.ActionNeeded)
		out.ActionNeeded = actionNeededCopy
	}

	out.Simulators = s.Simulators.Clone()

	if s.AgentSessions != nil {
		out.AgentSessions = make(map[string]AgentRef, len(s.AgentSessions))
		for sessionID, ref := range s.AgentSessions {
			out.AgentSessions[sessionID] = ref
		}
	}

	if s.Orders == nil {
		out.Orders = nil
		return out
	}

	out.Orders = make(map[string]OrderNode, len(s.Orders))
	for orderID, order := range s.Orders {
		orderCopy := order

		if order.Metadata != nil {
			metadataCopy := make(map[string]string, len(order.Metadata))
			for key, value := range order.Metadata {
				metadataCopy[key] = value
			}
			orderCopy.Metadata = metadataCopy
		}

		if order.Delivery != nil {
			deliveryCopy := *order.Delivery
			if order.Delivery.ProofLinks != nil {
				deliveryCopy.ProofLinks = append([]ProofLink(nil), order.Delivery.ProofLinks...)
			}
			orderCopy.Delivery = &deliveryCopy
		}

		if order.Stages != nil {
			stagesCopy := make([]StageNode, len(order.Stages))
			for i := range order.Stages {
				stageCopy := order.Stages[i]
				if order.Stages[i].Extra != nil {
					extraCopy := make(map[string]json.RawMessage, len(order.Stages[i].Extra))
					for key, value := range order.Stages[i].Extra {
						extraCopy[key] = append(json.RawMessage(nil), value...)
					}
					stageCopy.Extra = extraCopy
				}
				stageCopy.Attempts = cloneAttempts(order.Stages[i].Attempts)
				stagesCopy[i] = stageCopy
			}
			orderCopy.Stages = stagesCopy
		}

		orderCopy.Driver = CloneDriver(order.Driver)
		orderCopy.Agents = CloneAgents(order.Agents)

		out.Orders[orderID] = orderCopy
	}

	return out
}

func cloneAttempts(attempts []AttemptNode) []AttemptNode {
	if attempts == nil {
		return nil
	}
	out := make([]AttemptNode, len(attempts))
	for i, attempt := range attempts {
		attempt.ExitCode = ClonedExitCode(attempt.ExitCode)
		out[i] = attempt
	}
	return out
}

// LookupStage finds an order and stage by order ID and stage index.
// Returns the order, stage, and true if found; zero values and false otherwise.
func (s State) LookupStage(orderID string, stageIndex int) (OrderNode, StageNode, bool) {
	if stageIndex < 0 {
		return OrderNode{}, StageNode{}, false
	}
	order, ok := s.Orders[orderID]
	if !ok {
		return OrderNode{}, StageNode{}, false
	}
	if stageIndex >= len(order.Stages) {
		return OrderNode{}, StageNode{}, false
	}
	return order, order.Stages[stageIndex], true
}

// ClonedExitCode returns a deep copy of an exit code pointer.
func ClonedExitCode(code *int) *int {
	if code == nil {
		return nil
	}
	v := *code
	return &v
}

// OrderBusyIndex returns a map from order ID to stage index for stages in
// active states (dispatching, running, review). If an order has
// multiple busy stages, only the first is recorded.
func (s *State) OrderBusyIndex() map[string]int {
	idx := make(map[string]int)
	for orderID, order := range s.Orders {
		for _, stage := range order.Stages {
			if stage.Status.IsBusy() {
				idx[orderID] = stage.StageIndex
				break
			}
		}
	}
	return idx
}

// AttemptBySessionIndex returns a map from session ID to AttemptNode pointer
// for all attempts in state. If multiple attempts share a session ID, the
// last one encountered wins.
func (s *State) AttemptBySessionIndex() map[string]*AttemptNode {
	idx := make(map[string]*AttemptNode)
	for orderID := range s.Orders {
		order := s.Orders[orderID]
		for i := range order.Stages {
			for j := range order.Stages[i].Attempts {
				a := &order.Stages[i].Attempts[j]
				if a.SessionID != "" {
					idx[a.SessionID] = a
				}
			}
		}
	}
	return idx
}

// PendingEffectIndex is a placeholder for Phase 3. Returns an empty map.
func (s *State) PendingEffectIndex() map[string]struct{} {
	return map[string]struct{}{}
}

// Persist writes the state to path using atomic file write.
func (s *State) Persist(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode canonical state: %w", err)
	}
	if err := filex.WriteFileAtomic(path, append(data, '\n')); err != nil {
		return fmt.Errorf("persist canonical state: %w", err)
	}
	return nil
}

// Load reads canonical state from path. Returns a zero State and no error
// if the file does not exist (first run).
func Load(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return State{}, nil
		}
		return State{}, fmt.Errorf("read canonical state: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return State{}, nil
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("corrupted canonical state at %s: %w", path, err)
	}
	return s, nil
}

// Validate checks lifecycle invariants of the state. Returns the first
// violation found, or nil if the state is consistent.
func (s *State) Validate() error {
	seenAttemptIDs := make(map[string]string) // attemptID -> "order/stage" for error messages

	for orderID, order := range s.Orders {
		// Active order must have at least one non-terminal stage. Only
		// OrderActive: in_review orders have every stage terminal. A
		// delivery order whose last stage finished while it owed a rebase
		// stays active until the rebase reports.
		syncing := order.Delivery != nil && order.Delivery.Branch != "" && order.Delivery.SyncPending
		if order.Status == OrderActive && !syncing {
			hasNonTerminal := false
			for _, stage := range order.Stages {
				if !stage.Status.IsTerminal() {
					hasNonTerminal = true
					break
				}
			}
			if !hasNonTerminal {
				return fmt.Errorf("order %q has status active but all stages are terminal", orderID)
			}
		}

		for i, stage := range order.Stages {
			// Stage indexes must be sequential starting at 0.
			if stage.StageIndex != i {
				return fmt.Errorf("order %q stage %d has index %d (expected %d)", orderID, i, stage.StageIndex, i)
			}

			// Running stage must have at least one running attempt.
			if stage.Status == StageRunning {
				hasRunningAttempt := false
				for _, a := range stage.Attempts {
					if a.Status == AttemptRunning {
						hasRunningAttempt = true
						break
					}
				}
				if !hasRunningAttempt {
					return fmt.Errorf("order %q stage %d has status running but no attempt is running", orderID, i)
				}
			}

			// A terminal stage has no live attempt.
			if stage.Status.IsTerminal() {
				for _, a := range stage.Attempts {
					if a.Status == AttemptLaunching || a.Status == AttemptRunning {
						return fmt.Errorf("order %q stage %d is %s but attempt %q is %s", orderID, i, stage.Status, a.AttemptID, a.Status)
					}
				}
			}

			// AttemptIDs must be unique across the entire state.
			for _, a := range stage.Attempts {
				if a.AttemptID == "" {
					continue
				}
				loc := fmt.Sprintf("order %q stage %d", orderID, i)
				if prevLoc, exists := seenAttemptIDs[a.AttemptID]; exists {
					return fmt.Errorf("attempt %q appears in both %s and %s", a.AttemptID, prevLoc, loc)
				}
				seenAttemptIDs[a.AttemptID] = loc
			}
		}

		if err := validateAgents(orderID, order, seenAttemptIDs); err != nil {
			return err
		}
	}

	if err := s.validateAgentSessions(); err != nil {
		return err
	}
	return s.validateSimulators()
}
