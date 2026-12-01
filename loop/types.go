package loop

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statusfile"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/angelocarasig/polaris/worktree"
)

type State string

const (
	StateRunning  State = "running"
	StatePaused   State = "paused"
	StateDraining State = "draining"
	StateIdle     State = "idle"
)

// Type aliases — orderx is canonical.
type Stage = orderx.Stage
type Order = orderx.Order
type OrdersFile = orderx.OrdersFile

// Re-export orderx status constants for in-package use.
const (
	StageStatusPending   = orderx.StageStatusPending
	StageStatusActive    = orderx.StageStatusActive
	StageStatusCompleted = orderx.StageStatusCompleted
	StageStatusFailed    = orderx.StageStatusFailed
	StageStatusCancelled = orderx.StageStatusCancelled
)

const (
	OrderStatusActive    = orderx.OrderStatusActive
	OrderStatusCompleted = orderx.OrderStatusCompleted
	OrderStatusFailed    = orderx.OrderStatusFailed
)

type StageResultStatus string

const (
	StageResultCompleted StageResultStatus = "completed"
	StageResultFailed    StageResultStatus = "failed"
	StageResultCancelled StageResultStatus = "cancelled"
)

type ControlCommand struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	OrderID  string `json:"order_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Target   string `json:"target,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Value    string `json:"value,omitempty"`
	TaskKey  string `json:"task_key,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Skill    string `json:"skill,omitempty"`
	// ExtraPrompt is the scheduling context of an add-stage stage.
	ExtraPrompt string `json:"extra_prompt,omitempty"`
	// Title, Description, Labels, Priority and Backlog are the new issue of
	// an issue-create command.
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	Priority    int      `json:"priority,omitempty"`
	// Backlog files the issue in the tracker's backlog, such as a cleanup.
	Backlog bool      `json:"backlog,omitempty"`
	At      time.Time `json:"at,omitempty"`
	// AgentID, Role, Effort, Branch, Goal and AllowMarkdown describe an
	// agent-spawn's agent (Skill and Model too); AgentID alone names the
	// agent of agent-steer (Prompt is the message), agent-stop (Prompt is
	// the reason), agent-report and agent-merge.
	AgentID       string `json:"agent_id,omitempty"`
	Role          string `json:"role,omitempty"`
	Effort        string `json:"effort,omitempty"`
	Branch        string `json:"branch,omitempty"`
	Goal          string `json:"goal,omitempty"`
	AllowMarkdown bool   `json:"allow_markdown,omitempty"`
	// Criteria, Inputs, Constraints, Scope, ReportFormat and Notes are the
	// rest of an agent-spawn's brief, which the loop writes with Goal.
	Criteria     []string `json:"criteria,omitempty"`
	Inputs       []string `json:"inputs,omitempty"`
	Constraints  []string `json:"constraints,omitempty"`
	Scope        []string `json:"scope,omitempty"`
	ReportFormat string   `json:"report_format,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	// ReportPath and Blocked are an agent-report's report and whether the
	// agent cannot go on without the driver.
	ReportPath string `json:"report_path,omitempty"`
	Blocked    bool   `json:"blocked,omitempty"`
	// Force lets an agent-discard drop a worktree's uncommitted changes;
	// Reject lets it drop a done agent's unmerged work.
	Force  bool `json:"force,omitempty"`
	Reject bool `json:"reject,omitempty"`
	// Caller is the agent running the command (its POLARIS_AGENT_ID), or
	// empty for the driver: an agent-spawn's spawner, an agent-steer's
	// sender.
	Caller string `json:"caller,omitempty"`
	// LeaseID is the lease a sim-release ends. A sim-acquire names its
	// holder by AgentID, or TaskKey for the order's running stage.
	LeaseID string `json:"lease_id,omitempty"`
}

type ControlAck struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	// OrderID, AgentID, Target and Caller repeat the command's, so the ack
	// file is a record of who acted on what: `polaris order timeline`
	// reads steers, discards and leases from it.
	OrderID string             `json:"order_id,omitempty"`
	AgentID string             `json:"agent_id,omitempty"`
	Target  string             `json:"target,omitempty"`
	Caller  string             `json:"caller,omitempty"`
	Status  string             `json:"status"`
	Message string             `json:"message,omitempty"`
	Failure *ControlAckFailure `json:"failure,omitempty"`
	At      time.Time          `json:"at"`
	// Result is what a command that answers with data returned, such as an
	// agent-spawn's agent ID or an agent-merge's head and conflicts.
	Result json.RawMessage `json:"result,omitempty"`
}

type StageResult struct {
	OrderID      string
	StageIndex   int
	Attempt      int
	Status       StageResultStatus
	SessionID    string
	Generation   uint64
	IsSchedule   bool
	IsBootstrap  bool
	WorktreeName string
	WorktreePath string
	Error        error
	CompletedAt  time.Time
}

// cookIdentity holds the fields shared across all cook handle types.
type cookIdentity struct {
	orderID    string
	stageIndex int
	stage      Stage
	plan       []string
}

type cookHandle struct {
	cookIdentity
	orderStatus       orderx.OrderStatus
	session           loopruntime.SessionHandle
	worktreeName      string
	worktreePath      string
	attempt           int
	generation        uint64
	startedAt         time.Time
	displayName       string // stable kitchen name, preserved across retries
	dispatchedRuntime string // actual runtime used (may differ from stage.Runtime after fallback)
	// released, closed, stops the session's watcher without a result: the
	// session outlives its stage as a driver kept open for review.
	released chan struct{}
}

type WorktreeManager interface {
	Create(name string, opts ...worktree.CreateOpts) error
	Cleanup(name string, opts ...worktree.CleanupOpts) error
	// Head returns the commit checked out in the named worktree.
	Head(name string) (string, error)
	// Status lists the named worktree's uncommitted and untracked paths.
	Status(name string) ([]string, error)
	// CommitAll commits every change in the named worktree and returns its
	// head. A clean worktree makes no commit.
	CommitAll(name, message string) (string, error)
	// SanitizeMessages rewrites the messages of branch's commits not
	// reachable from exclude to their first line with no attribution,
	// keeping every tree, and moves branch to the rewritten head. It returns
	// worktree.ErrBranchMismatch, touching nothing, when the named worktree
	// has another branch checked out.
	SanitizeMessages(name, branch string, exclude ...string) (worktree.SanitizeResult, error)
	// MergeBase returns the best common ancestor of the named worktree's
	// head and upstream, a ref such as refs/remotes/origin/main.
	MergeBase(name, upstream string) (string, error)
	// IsAncestor reports whether commit ancestor is descendant or one of
	// its ancestors, in the named worktree's repository.
	IsAncestor(name, ancestor, descendant string) (bool, error)
	// Rebase rebases the named worktree's branch onto onto, aborting any
	// leftover rebase first. A conflict is aborted and returned as a
	// *worktree.MergeConflictError.
	Rebase(ctx context.Context, name, onto string) (worktree.RebaseResult, error)
	// BranchExists reports whether a local branch exists.
	BranchExists(branch string) bool
	// DeleteBranch force-deletes exactly the named local branch. Delete an
	// order branch with it, never with Cleanup: Cleanup guesses the branch
	// from the worktree name.
	DeleteBranch(branch string) error
	// PatchesLanded reports whether every commit of the local branch is,
	// by patch, on the integration branch or on one of others, so deleting
	// it loses nothing. Rebased and cherry-picked commits count; a squash
	// merge does not.
	PatchesLanded(branch string, others ...string) (bool, error)
	// RemoveWorktree removes the named worktree without force, keeping its
	// branch; it fails when the worktree has local changes.
	RemoveWorktree(name string) error
}

type MiseBuilder interface {
	Build(ctx context.Context, activeSummary mise.ActiveSummary, recentHistory []mise.HistoryItem) (mise.Brief, []string, bool, error)
}

type Monitor interface {
	// RunOnce refreshes session meta and stops finished sessions that are
	// still running, only among tracked, the sessions the loop runs.
	RunOnce(ctx context.Context, tracked []string) ([]monitor.SessionMeta, error)
}

// GitHub is the delivery boundary to GitHub, implemented by *github.Client.
// The loop never merges; the land agent does.
type GitHub interface {
	// Repository is the delivery repository as owner/repo. Agent sessions
	// get it as GH_REPO so their own gh calls hit it, not whichever remote
	// gh would guess from the checkout.
	Repository() string
	Push(ctx context.Context, branch string) error
	CreatePR(ctx context.Context, in github.CreatePRInput) (github.PRRef, error)
	EditPR(ctx context.Context, number int, bodyFile string, attachments []github.Attachment) error
	MarkReady(ctx context.Context, number int) error
	MarkDraft(ctx context.Context, number int) error
	ClosePR(ctx context.Context, number int) error
	CommentPR(ctx context.Context, number int, body string) error
	ViewPR(ctx context.Context, number int) (github.PRState, error)
	PRBody(ctx context.Context, number int) (string, error)
	// CommitRefs finds which of shas the PR holds and which are on its
	// base; see github.Client.CommitRefs.
	CommitRefs(ctx context.Context, number int, shas []string) (map[string]github.CommitRef, error)
	LineComments(ctx context.Context, number int) ([]github.LineComment, error)
	PRForBranch(ctx context.Context, branch string) (github.PRSummary, bool, error)
	DeleteRemoteBranch(ctx context.Context, branch string) error
	RemoteHead(ctx context.Context, base string) (string, error)
	Fetch(ctx context.Context, base string) error
	PushLease(ctx context.Context, branch, expect string) error
}

type Dependencies struct {
	GitHub         GitHub // nil until delivery is wired
	Runtimes       map[string]loopruntime.Runtime
	Worktree       WorktreeManager
	Tracker        tracker.Tracker
	Mise           MiseBuilder
	Monitor        Monitor
	Registry       taskreg.Registry
	EventSink      dispatcher.SessionEventSink
	Logger         *slog.Logger
	Now            func() time.Time
	OrdersFile     string
	OrdersNextFile string
	StatusFile     string
	// Simulators clones the simulators that [proof.ios] leases hold; nil
	// where there are none (outside macOS).
	Simulators SimulatorDriver
}

type Loop struct {
	projectDir  string
	runtimeDir  string
	config      config.Config
	registry    taskreg.Registry
	registryErr error
	deps        Dependencies
	logger      *slog.Logger
	events      *event.LoopEventWriter
	// orderRecords keeps each order's loop.ndjson: the warnings naming it,
	// and its sessions reattached after a restart.
	orderRecords *orderRecorder

	// Components — field-grouping sub-structs.
	cooks         cookTracker
	cmds          cmdProcessor
	completionBuf completionBuffer

	state             State
	registryStale     atomic.Bool
	registryFailCount int

	watcherWG    sync.WaitGroup
	shutdownOnce sync.Once
	// detaching closes when Shutdown detaches the sessions, so nothing
	// waits any longer for them to end.
	detaching          chan struct{}
	watcherCount       atomic.Int64
	dispatchGeneration atomic.Uint64

	bootstrapAttempts  int
	bootstrapExhausted bool
	bootstrapInFlight  *cookHandle

	// agents holds the sessions of the orders' role agents.
	agents agentRunner
	// sims holds the simulator clones the loop made for leases.
	sims simRunner
	// cleanups tracks the cleanup of done orders' leftovers.
	cleanups orderCleanups

	schedulePromoted     bool      // set when consumeOrdersNext promotes after a schedule dispatch
	scheduleNothingUntil time.Time // cooldown: suppress schedule re-spawn until this time
	lastPromotionError   string    // latest scheduler-output validation issue to inject into next schedule prompt
	// unresolvedWarnings name the stages the last promotion dropped because
	// no skill runs them; the snapshot shows them until a promotion drops
	// none.
	unresolvedWarnings []string
	// schedulerWake tracks the unscheduled backlog the live scheduler
	// session last saw, so a change to it starts a new turn.
	schedulerWake schedulerWake
	// schedulerWakeResults carries wake sends' results back to the loop
	// goroutine.
	schedulerWakeResults chan schedulerWakeResult

	activeSummary  mise.ActiveSummary
	recentHistory  []mise.HistoryItem
	publishedState atomic.Pointer[LoopState]

	lastStatus statusfile.Status

	// V2 canonical state — event-sourced pipeline.
	canonical       state.State
	canonicalLoaded bool
	effectLedger    *reducer.EffectLedger
	effects         *effectExecutor
	eventCounter    atomic.Uint64
	// external polls the tracker and GitHub; its observations are applied
	// in runCycleMaintenance.
	external *externalSyncer

	reconciledFailures []reconciledFailure
	lastMiseWarnings   []string
	// backlog is the tracker issues in the latest mise brief. order_created
	// takes an order's tracker ref from the issue whose key is its ID.
	backlog []tracker.Issue

	lastLoopFailure *LoopFailureEnvelope

	// flaggedCommits holds the commits already reported as mentioning AI,
	// so each is reported once.
	flaggedCommits map[string]bool

	// Test hooks — nil in production. These allow tests to simulate crashes
	// at specific points in the state-persistence pipeline.
	TestFlushBarrier      func() // called between file writes in flushState()
	TestControlAckBarrier func() // called between command processing and ack write in processControlCommands()
}
