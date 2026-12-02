package snapshot

//go:generate go tool tygo generate --config ../../tygo.yaml

import (
	"encoding/json"
	"time"

	"github.com/angelocarasig/polaris/loop"
)

// TraceFilter categorizes event lines for filtering.
type TraceFilter string

const (
	TraceFilterAll    TraceFilter = "all"
	TraceFilterTools  TraceFilter = "tools"
	TraceFilterThink  TraceFilter = "think"
	TraceFilterTicket TraceFilter = "ticket"
)

// LoopState constants.
const (
	LoopStateRunning  = "running"
	LoopStatePaused   = "paused"
	LoopStateDraining = "draining"
	LoopStateIdle     = "idle"
)

// Health constants.
const (
	HealthGreen  = "green"
	HealthYellow = "yellow"
	HealthRed    = "red"
)

// Snapshot is a point-in-time view of all loop state.
type Snapshot struct {
	UpdatedAt time.Time `json:"updated_at"`
	LoopState string    `json:"loop_state"`

	Sessions []Session `json:"sessions"`
	Active   []Session `json:"active"`
	Recent   []Session `json:"recent"`
	Orders   []Order   `json:"orders"`
	// Backlog lists the tracker issues in mise.json that no order delivers
	// yet, in backlog order.
	Backlog []IssueView `json:"backlog"`

	ActiveOrderIDs  []string               `json:"active_order_ids"`
	ActionNeeded    []string               `json:"action_needed"`
	EventsBySession map[string][]EventLine `json:"events_by_session"`
	FeedEvents      []FeedEvent            `json:"feed_events"`
	// TotalCostUSD sums SessionCosts: every session the snapshot knows.
	TotalCostUSD float64 `json:"total_cost_usd"`
	// SessionCosts is, by session ID, the cost of every session the
	// snapshot knows: live cooks, finished ones, and each order's stage
	// attempts, driver and agent attempts. Never nil.
	SessionCosts map[string]float64 `json:"session_costs"`

	Mode           string   `json:"mode"`
	MaxConcurrency int      `json:"max_concurrency"`
	Warnings       []string `json:"warnings"`

	// Tracker is the tracker the New issue dialog files into.
	Tracker TrackerView `json:"tracker"`
	// Links are the sidebar's quick links to the project's pages elsewhere.
	Links LinksView `json:"links"`
	// IssueCreates are recent New issue requests, oldest first.
	IssueCreates []IssueCreateView `json:"issue_creates"`
	// Simulators are the simulator leases shared by every order.
	Simulators SimulatorsView `json:"simulators"`
}

// TrackerView names the loop's tracker ("local" or "linear") and its opt-in
// label, which every new issue carries ("" for the local tracker, where
// every item is in).
type TrackerView struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
}

// LinksView holds the web addresses of the project's tracker board (Linear
// only) and GitHub repository (only with GitHub delivery on). An empty
// string means there is no such link.
type LinksView struct {
	TrackerURL string `json:"tracker_url"`
	RepoURL    string `json:"repo_url"`
}

// IssueCreateView is one New issue request: "pending" while the tracker is
// filing it (Error is the last attempt's failure, if any), "created" with
// the new issue's key, or "failed" with why.
type IssueCreateView struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Key       string `json:"key,omitempty"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Session represents a single agent session.
type Session struct {
	ID                    string    `json:"id"`
	DisplayName           string    `json:"display_name"`
	Status                string    `json:"status"`
	Runtime               string    `json:"runtime"`
	Provider              string    `json:"provider"`
	Model                 string    `json:"model"`
	TotalCostUSD          float64   `json:"total_cost_usd"`
	DurationSeconds       int64     `json:"duration_seconds"`
	LastActivity          time.Time `json:"last_activity"`
	CurrentAction         string    `json:"current_action"`
	Health                string    `json:"health"`
	ContextWindowUsagePct float64   `json:"context_window_usage_pct"`
	RetryCount            int       `json:"retry_count"`
	IdleSeconds           int64     `json:"idle_seconds"`
	LoopState             string    `json:"loop_state"`
	RemoteHost            string    `json:"remote_host,omitempty"`
	DispatchWarning       string    `json:"dispatch_warning,omitempty"`
	WorktreeName          string    `json:"worktree_name,omitempty"`
	TaskKey               string    `json:"task_key,omitempty"`
	Title                 string    `json:"title,omitempty"`
}

// Order is a pipeline of stages in the snapshot.
type Order struct {
	ID        string   `json:"id"`
	Title     string   `json:"title,omitempty"`
	Plan      []string `json:"plan,omitempty"`
	Rationale string   `json:"rationale,omitempty"`
	Stages    []Stage  `json:"stages"`
	Status    string   `json:"status"`
	// Done says the order is completed or cancelled: its tracker issue is
	// done or cancelled, or it was closed. Its driver session has ended, and
	// nothing steers it or its agents.
	Done bool `json:"done"`
	// CompletedAt is when a finished (completed, failed or cancelled) order
	// ended: the latest CompletedAt of its stages. Zero while the order is
	// open, or when no stage recorded an end.
	CompletedAt time.Time `json:"completed_at,omitzero"`
	// Delivery is set for orders delivered as a PR.
	Delivery *DeliveryView `json:"delivery,omitempty"`
	// Driver is the session that owns the order; nil until one starts.
	Driver *DriverView `json:"driver"`
	// Agents are the role agents run for the order, in request order.
	Agents []AgentView `json:"agents"`
	// Handover are the order's handover documents: the driver's plan and
	// log, then each agent's brief and report, at most 50, the newest
	// agents' kept. Never nil.
	Handover []HandoverFile `json:"handover"`
}

// DriverView is an order's driver session.
type DriverView struct {
	SessionID string `json:"session_id"`
	// Status is queued, running, blocked, done, failed or stopped.
	Status string `json:"status"`
	// Open says the driver's session is kept running, idle, while the order
	// is in review: a steer reaches it and starts a new review round.
	Open bool `json:"open"`
}

// HandoverFile is one handover document of an order. Kind is plan, brief
// or report; AgentID names the agent of a brief or report. Path is
// relative to the state directory, with forward slashes.
type HandoverFile struct {
	Kind      string    `json:"kind"`
	AgentID   string    `json:"agent_id,omitempty"`
	Path      string    `json:"path"`
	Bytes     int64     `json:"bytes"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SimulatorsView is the shared simulators: how many may exist and every
// lease, in queue order.
type SimulatorsView struct {
	Capacity int            `json:"capacity"`
	Leases   []SimLeaseView `json:"leases"`
}

// SimLeaseView is one lease on a simulator. Holder is the agent ID, or the
// task key of the stage that holds it.
type SimLeaseView struct {
	LeaseID     string    `json:"lease_id"`
	OrderID     string    `json:"order_id"`
	Holder      string    `json:"holder"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	UDID        string    `json:"udid"`
	Error       string    `json:"error"`
	RequestedAt time.Time `json:"requested_at"`
	GrantedAt   time.Time `json:"granted_at"`
	// Behind is the holder a waiting lease waits on, as order/holder.
	Behind string `json:"behind"`
	// Summary says where the lease is, for a person to read.
	Summary string `json:"summary"`
}

// AgentView is one role agent of an order: what it is, where it works,
// how it is doing and its sessions.
type AgentView struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Skill  string `json:"skill"`
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
	// Status is queued, running, blocked, done, failed or stopped.
	Status     string `json:"status"`
	SessionID  string `json:"session_id,omitempty"`
	Worktree   string `json:"worktree,omitempty"`
	Branch     string `json:"branch,omitempty"`
	BriefPath  string `json:"brief_path,omitempty"`
	ReportPath string `json:"report_path,omitempty"`
	Goal       string `json:"goal,omitempty"`
	// Criteria are the success criteria its brief names. Never nil.
	Criteria []string `json:"criteria"`
	// Resumes counts the sessions started because the one before ended
	// without a report, since the agent was requested or last reopened.
	Resumes int `json:"resumes"`
	// SpawnedBy is the agent that spawned this one, such as a student's
	// teacher; empty for the driver.
	SpawnedBy    string    `json:"spawned_by,omitempty"`
	RequestedAt  time.Time `json:"requested_at"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	LastActivity time.Time `json:"last_activity"`
	// BlockedAt is when the agent blocked on the driver, kept when it
	// ended blocked.
	BlockedAt time.Time `json:"blocked_at,omitzero"`
	// Attempts are the agent's sessions, oldest first.
	Attempts []StageAttempt `json:"attempts,omitempty"`
	// Visits are when each of the agent's visits began, oldest first: its
	// first session, each session it was reopened for, and its request
	// while it waits for its first or a reopened session. A resumed or
	// retried session continues the visit before it. The topology orders
	// an order's steps by them. Never nil.
	Visits []time.Time `json:"visits"`
}

// DeliveryView is what the PR-style review and the workpad show for an
// order delivered as a PR: its branch, PR, tracker issue and proof.
type DeliveryView struct {
	Branch  string `json:"branch"`
	BaseSHA string `json:"base_sha"`
	HeadSHA string `json:"head_sha"`
	// PR is nil until the order's draft PR opens.
	PR *PullRequestView `json:"pr,omitempty"`
	// Issue is nil when the order has no tracker issue.
	Issue         *IssueView `json:"issue,omitempty"`
	ReviewRound   int        `json:"review_round"`
	LastLandError string     `json:"last_land_error,omitempty"`
	// LastPublishError is set when publishing the PR failed for good; the
	// review page offers a retry.
	LastPublishError string `json:"last_publish_error,omitempty"`
	// HoldPR is on while the order is kept off GitHub: no PR is raised
	// until the user turns it off.
	HoldPR bool `json:"hold_pr"`
	// ReviewAction is the action ("approve", "rework" or "close") the
	// reviewer requested for the current round of an order still in
	// review: sent to the tracker, waiting for the poller to see it.
	ReviewAction string `json:"review_action,omitempty"`
	// ReviewActionError is why the reviewer's last action failed for good,
	// for an order still in review; the reviewer may act again.
	ReviewActionError string `json:"review_action_error,omitempty"`
	// Proof lists the order's registered proof in manifest order.
	Proof []ProofView `json:"proof"`
}

// PullRequestView is the order's GitHub PR.
type PullRequestView struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Draft  bool   `json:"draft"`
}

// IssueView is a tracker issue: one an order delivers, or one waiting in
// the backlog. Title, State, Labels, BlockedBy and Priority come from the
// mise.json backlog entry when there is one; an order's issue without one
// falls back to the order title and the last tracker state the poller
// observed.
type IssueView struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
	// Provider is the tracker that holds the issue ("linear", "local"),
	// from its order's tracker ref; empty for an issue with no order.
	Provider  string   `json:"provider,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	// Priority is the tracker's priority; 0 means none.
	Priority int `json:"priority,omitempty"`
}

// ProofView is one proof manifest item as the review UI shows it.
type ProofView struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Caption string `json:"caption,omitempty"`
	// URL serves the item's file: /api/proof/<order>/<file>.
	URL   string `json:"url"`
	SHA   string `json:"sha"`
	Stage string `json:"stage,omitempty"`
	// AgentID and SessionID name the agent and session that registered the
	// item; empty for proof registered outside an agent session.
	AgentID   string `json:"agent_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// Meta holds kind-specific facts; see proof.ProofItem for the schemas.
	Meta map[string]any `json:"meta,omitempty" tstype:"{ [key: string]: unknown }"`
	// Stale is true when code changed between SHA and the order's HeadSHA.
	// Commits that touch only markdown or .polaris/brain/ do not count.
	Stale bool `json:"stale"`
	// Superseded is true when a later run of the same stage registered
	// proof of the same kind.
	Superseded bool `json:"superseded"`
}

// Stage is a unit of work within an order in the snapshot.
type Stage struct {
	TaskKey     string                     `json:"task_key,omitempty"`
	Prompt      string                     `json:"prompt,omitempty"`
	Skill       string                     `json:"skill,omitempty"`
	Provider    string                     `json:"provider"`
	Model       string                     `json:"model"`
	Runtime     string                     `json:"runtime,omitempty"`
	Status      string                     `json:"status"`
	Extra       map[string]json.RawMessage `json:"extra,omitempty"`
	SessionID   string                     `json:"session_id,omitempty"`
	Kind        string                     `json:"kind,omitempty"`
	ReviewRound int                        `json:"review_round,omitempty"`
	// StartedAt and CompletedAt come from the stage's last attempt; zero
	// until it starts or finishes.
	StartedAt   time.Time `json:"started_at,omitzero"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	// Note is the last attempt's error for a failed stage, or the blocking
	// message of a stage parked in review; empty otherwise.
	Note string `json:"note,omitempty"`
	// SupersededBy is the index of the later stage that re-ran this one
	// after it ended without finishing a run; that stage's row stands for
	// both.
	SupersededBy *int `json:"superseded_by,omitempty"`
	// EarlierAttempts are the runs the stage's row folds in before its last
	// attempt, oldest first.
	EarlierAttempts []StageAttempt `json:"earlier_attempts,omitempty"`
	// WaitingForWriter is the agent writing on the order branch that this
	// finished stage waits for before Polaris commits it; empty otherwise.
	WaitingForWriter string `json:"waiting_for_writer,omitempty"`
}

// StageAttempt is one earlier run of a stage.
type StageAttempt struct {
	AttemptID   string    `json:"attempt_id"`
	SessionID   string    `json:"session_id,omitempty"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"started_at,omitzero"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	Error       string    `json:"error,omitempty"`
	// Reason is why the run was stopped, or why a stage was parked.
	Reason string `json:"reason,omitempty"`
}

// EventLine is a single parsed event in a session trace.
type EventLine struct {
	At       time.Time   `json:"at"`
	Label    string      `json:"label"`
	Body     string      `json:"body"`
	Category TraceFilter `json:"category"`
}

// FeedEvent is one event in the feed timeline.
type FeedEvent struct {
	SessionID string                     `json:"session_id"`
	AgentName string                     `json:"agent_name"`
	TaskType  string                     `json:"task_type"`
	At        time.Time                  `json:"at"`
	Label     string                     `json:"label"`
	Body      string                     `json:"body"`
	Category  string                     `json:"category"`
	Failure   *loop.EventFailureMetadata `json:"failure,omitempty"`
}
