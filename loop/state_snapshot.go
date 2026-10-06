package loop

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/reducer"
	canonstate "github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

type CookSummary struct {
	SessionID    string    `json:"session_id"`
	OrderID      string    `json:"order_id"`
	TaskKey      string    `json:"task_key,omitempty"`
	Skill        string    `json:"skill,omitempty"`
	Runtime      string    `json:"runtime,omitempty"`
	Provider     string    `json:"provider,omitempty"`
	Model        string    `json:"model,omitempty"`
	WorktreeName string    `json:"worktree_name,omitempty"`
	StartedAt    time.Time `json:"started_at"`
	DisplayName  string    `json:"display_name,omitempty"`
	Status       string    `json:"status"`
	TotalCostUSD float64   `json:"total_cost_usd"`
}

type LoopState struct {
	UpdatedAt      time.Time               `json:"updated_at"`
	Projection     projection.SnapshotView `json:"projection"`
	ActiveCooks    []CookSummary           `json:"active_cooks"`
	RecentHistory  []mise.HistoryItem      `json:"recent_history"`
	Status         string                  `json:"status"`
	ActiveSummary  mise.ActiveSummary      `json:"active_summary"`
	TotalCostUSD   float64                 `json:"total_cost_usd"`
	MaxConcurrency int                     `json:"max_concurrency"`
	Warnings       []string                `json:"warnings"`
	// Tracker is the tracker new issues are filed in.
	Tracker TrackerInfo `json:"tracker"`
	// Links are the project's pages elsewhere, for the UI's quick links.
	Links ProjectLinks `json:"links"`
	// IssueCreates are the New issue requests still in the effect ledger,
	// oldest first.
	IssueCreates []IssueCreateStatus `json:"issue_creates"`
	// HeldStages are the finished stages whose completion waits for an
	// agent writing on the order branch, by order.
	HeldStages []HeldStage `json:"held_stages"`
}

// HeldStage is a finished stage the loop holds until WriterID, the agent
// writing on its order branch, ends.
type HeldStage struct {
	OrderID    string `json:"order_id"`
	StageIndex int    `json:"stage_index"`
	WriterID   string `json:"writer_id"`
}

// heldStages lists the held completions, by order ID.
func (l *Loop) heldStages() []HeldStage {
	var held []HeldStage
	for orderID, result := range l.cooks.heldCompletions {
		writer, busy := l.canonical.Orders[orderID].OrderBranchWriter()
		if !busy {
			continue
		}
		held = append(held, HeldStage{OrderID: orderID, StageIndex: result.StageIndex, WriterID: writer.ID})
	}
	sort.Slice(held, func(i, j int) bool { return held[i].OrderID < held[j].OrderID })
	return held
}

// TrackerInfo names the loop's tracker and the label that opts an issue in
// to Polaris ("" for the local tracker, where every item is in).
type TrackerInfo struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
}

// ProjectLinks are the web addresses of the project's tracker board and
// delivery repository; "" means there is none to link to.
type ProjectLinks struct {
	TrackerURL string `json:"tracker_url"`
	RepoURL    string `json:"repo_url"`
}

// boardLinker is a tracker with a web board, such as Linear's.
type boardLinker interface {
	BoardURL() string
}

// projectLinks reads the tracker's board and the delivery repository's web
// addresses. The local tracker has no board; without GitHub delivery there
// is no repository link.
func (l *Loop) projectLinks() ProjectLinks {
	var links ProjectLinks
	if board, ok := l.deps.Tracker.(boardLinker); ok {
		links.TrackerURL = board.BoardURL()
	}
	if l.deps.GitHub != nil {
		links.RepoURL = github.RepoWebURL(l.deps.GitHub.Repository())
	}
	return links
}

// Issue create statuses.
const (
	IssueCreatePending = "pending"
	IssueCreateCreated = "created"
	IssueCreateFailed  = "failed"
)

// IssueCreateStatus is how one New issue request stands. Error is why it
// failed, or, while pending, why the last attempt did.
type IssueCreateStatus struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Key       string `json:"key,omitempty"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	Error     string `json:"error,omitempty"`
}

// trackerInfo describes the configured tracker for the New issue dialog.
func (l *Loop) trackerInfo() TrackerInfo {
	info := TrackerInfo{Provider: trackerProvider(l.config)}
	if info.Provider == trackerProviderLinear {
		info.Label = l.config.Tracker.Linear.Label
	}
	return info
}

// issueCreateStatuses reads each tracker_create effect's progress from the
// ledger.
func (l *Loop) issueCreateStatuses() []IssueCreateStatus {
	if l.effectLedger == nil {
		return nil
	}
	var out []IssueCreateStatus
	for _, record := range l.effectLedger.All() {
		if record.Effect.Type != reducer.EffectTrackerCreate {
			continue
		}
		var input reducer.TrackerCreatePayload
		_ = json.Unmarshal(record.Effect.Payload, &input)
		status := IssueCreateStatus{RequestID: input.RequestID, Status: IssueCreatePending, Title: input.Title}
		switch record.Status {
		case reducer.EffectLedgerDone:
			var result TrackerCreateResult
			if record.Result != nil {
				_ = json.Unmarshal(record.Result.Payload, &result)
			}
			if result.Outcome == trackerOutcomeCreated {
				status.Status = IssueCreateCreated
				status.Key, status.URL = result.Key, result.URL
				status.Title = stringx.FirstNonEmpty(result.Title, status.Title)
			} else {
				status.Status = IssueCreateFailed
				status.Error = stringx.FirstNonEmpty(result.Error, "tracker refused the issue")
			}
		case reducer.EffectLedgerFailed:
			status.Status = IssueCreateFailed
			if record.Result != nil {
				status.Error = record.Result.Error
			}
		default:
			if record.Result != nil {
				status.Error = record.Result.Error
			}
		}
		out = append(out, status)
	}
	return out
}

func (l *Loop) publishState() {
	snapshot := l.buildLoopStateSnapshot()
	l.publishedState.Store(snapshot)
}

func (l *Loop) State() LoopState {
	current := l.publishedState.Load()
	if current == nil {
		return LoopState{}
	}
	return cloneLoopState(*current)
}

func (l *Loop) buildLoopStateSnapshot() *LoopState {
	projected := projection.SnapshotView{}
	if bundle, err := projection.Project(l.canonical, mode.ModeState{
		EffectiveMode: l.canonical.Mode,
		Epoch:         l.canonical.ModeEpoch,
	}); err == nil {
		projected = bundle.SnapshotView
	}
	activeCooks := make([]CookSummary, 0, len(l.cooks.activeCooksByOrder)+1)
	totalCost := 0.0
	for _, cook := range l.cooks.activeCooksByOrder {
		l.appendActiveCookSummary(&activeCooks, &totalCost, cook)
	}
	// Bootstrap sessions are tracked separately from activeCooksByOrder but
	// still need to appear in snapshots so the UI can route to the live actor.
	l.appendActiveCookSummary(&activeCooks, &totalCost, l.bootstrapInFlight)
	sort.Slice(activeCooks, func(i, j int) bool {
		return activeCooks[i].SessionID < activeCooks[j].SessionID
	})

	return &LoopState{
		UpdatedAt:      l.deps.Now().UTC(),
		Projection:     projected,
		ActiveCooks:    activeCooks,
		RecentHistory:  l.snapshotRecentHistory(),
		Status:         string(l.state),
		ActiveSummary:  l.snapshotActiveSummary(),
		TotalCostUSD:   totalCost,
		MaxConcurrency: l.config.Concurrency.MaxConcurrency,
		Warnings:       append(append([]string(nil), l.lastMiseWarnings...), l.keptWorktreeWarnings()...),
		Tracker:        l.trackerInfo(),
		Links:          l.projectLinks(),
		IssueCreates:   l.issueCreateStatuses(),
		HeldStages:     l.heldStages(),
	}
}

func (l *Loop) appendActiveCookSummary(activeCooks *[]CookSummary, totalCost *float64, cook *cookHandle) {
	if cook == nil || cook.session == nil {
		return
	}
	sessionCost := cook.session.TotalCost()
	*totalCost += sessionCost
	runtime := cook.dispatchedRuntime
	if runtime == "" {
		runtime = cook.stage.Runtime
	}
	*activeCooks = append(*activeCooks, CookSummary{
		SessionID:    cook.session.ID(),
		OrderID:      cook.orderID,
		TaskKey:      cook.stage.TaskKey,
		Skill:        cook.stage.Skill,
		Runtime:      runtime,
		Provider:     cook.stage.Provider,
		Model:        cook.stage.Model,
		WorktreeName: cook.worktreeName,
		StartedAt:    cook.startedAt,
		DisplayName:  cook.displayName,
		Status:       sessionStatusForSnapshot(cook.session.Outcome()),
		TotalCostUSD: sessionCost,
	})
}

// cloneDelivery deep-copies an order's delivery state for a published
// snapshot.
func cloneDelivery(d *canonstate.OrderDeliveryNode) *canonstate.OrderDeliveryNode {
	if d == nil {
		return nil
	}
	clone := *d
	clone.ProofLinks = append([]canonstate.ProofLink(nil), d.ProofLinks...)
	return &clone
}

func cloneLoopState(state LoopState) LoopState {
	cloned := state
	cloned.Projection = projection.SnapshotView{
		Orders:         make([]projection.OrderProjection, 0, len(state.Projection.Orders)),
		ActiveOrderIDs: append([]string(nil), state.Projection.ActiveOrderIDs...),
		ActionNeeded:   append([]string(nil), state.Projection.ActionNeeded...),
		Mode:           state.Projection.Mode,
		ModeEpoch:      state.Projection.ModeEpoch,
		SchemaVersion:  state.Projection.SchemaVersion,
		LastEventID:    state.Projection.LastEventID,
		GeneratedAt:    state.Projection.GeneratedAt,
	}
	for _, order := range state.Projection.Orders {
		stageCopy := make([]projection.StageProjection, 0, len(order.Stages))
		for _, stage := range order.Stages {
			stageClone := stage
			if stage.Extra != nil {
				stageClone.Extra = make(map[string]json.RawMessage, len(stage.Extra))
				for key, value := range stage.Extra {
					stageClone.Extra[key] = append(json.RawMessage(nil), value...)
				}
			}
			stageCopy = append(stageCopy, stageClone)
		}
		cloned.Projection.Orders = append(cloned.Projection.Orders, projection.OrderProjection{
			ID:        order.ID,
			Title:     order.Title,
			Plan:      append([]string(nil), order.Plan...),
			Rationale: order.Rationale,
			Status:    order.Status,
			Stages:    stageCopy,
			Delivery:  cloneDelivery(order.Delivery),
		})
	}
	cloned.ActiveCooks = append([]CookSummary(nil), state.ActiveCooks...)
	cloned.RecentHistory = append([]mise.HistoryItem(nil), state.RecentHistory...)
	cloned.Warnings = append([]string(nil), state.Warnings...)
	cloned.IssueCreates = append([]IssueCreateStatus(nil), state.IssueCreates...)
	cloned.HeldStages = append([]HeldStage(nil), state.HeldStages...)
	cloned.ActiveSummary = mise.ActiveSummary{
		Total:     state.ActiveSummary.Total,
		ByTaskKey: make(map[string]int, len(state.ActiveSummary.ByTaskKey)),
		ByStatus:  make(map[string]int, len(state.ActiveSummary.ByStatus)),
		ByRuntime: make(map[string]int, len(state.ActiveSummary.ByRuntime)),
	}
	for k, v := range state.ActiveSummary.ByTaskKey {
		cloned.ActiveSummary.ByTaskKey[k] = v
	}
	for k, v := range state.ActiveSummary.ByStatus {
		cloned.ActiveSummary.ByStatus[k] = v
	}
	for k, v := range state.ActiveSummary.ByRuntime {
		cloned.ActiveSummary.ByRuntime[k] = v
	}
	return cloned
}

func sessionStatusForSnapshot(outcome loopruntime.SessionOutcome) string {
	if outcome.Status == "" {
		return "running"
	}
	return stringx.Normalize(outcome.Status.String())
}
