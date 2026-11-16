package snapshot

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/loop"
)

const defaultContextWindowTokens = 200_000

// LoadSnapshot builds a Snapshot from in-memory LoopState. Session data comes
// from the loop's active cook tracking and recent history — no directory
// scanning or bulk event reading.
func LoadSnapshot(runtimeDir string, now time.Time, state loop.LoopState) (Snapshot, error) {
	sessions := make([]Session, 0, len(state.ActiveCooks)+len(state.RecentHistory))
	active := make([]Session, 0, len(state.ActiveCooks))
	recent := make([]Session, 0, len(state.RecentHistory))
	projected := state.Projection
	costs := sessionCosts(runtimeDir, state.ActiveCooks, state.RecentHistory, projected.Orders)

	reader := event.NewEventReader(runtimeDir)
	for _, cook := range state.ActiveCooks {
		status := stringx.Normalize(cook.Status)
		if status == "" {
			status = "running"
		}
		runtime := stringx.Normalize(cook.Runtime)
		var remoteHost string
		if runtime != "" && runtime != "process" {
			remoteHost = runtime
		}
		session := Session{
			ID:              cook.SessionID,
			DisplayName:     cook.DisplayName,
			Status:          status,
			Runtime:         cook.Runtime,
			Provider:        cook.Provider,
			Model:           cook.Model,
			LastActivity:    now.UTC(),
			WorktreeName:    cook.WorktreeName,
			TaskKey:         cook.TaskKey,
			TotalCostUSD:    costs[cook.SessionID],
			DurationSeconds: int64(now.Sub(cook.StartedAt).Seconds()),
			RemoteHost:      remoteHost,
		}
		enrichActiveSession(reader, cook.SessionID, &session)
		sessions = append(sessions, session)
		active = append(active, session)
	}

	for _, item := range state.RecentHistory {
		session := Session{
			ID:           item.SessionID,
			DisplayName:  item.SessionID,
			Status:       stringx.Normalize(item.Status),
			LastActivity: item.CompletedAt,
			TaskKey:      item.TaskKey,
			TotalCostUSD: costs[item.SessionID],
		}
		sessions = append(sessions, session)
		recent = append(recent, session)
	}

	sort.SliceStable(active, func(i, j int) bool {
		return active[i].ID < active[j].ID
	})
	sort.SliceStable(recent, func(i, j int) bool {
		if recent[i].LastActivity.Equal(recent[j].LastActivity) {
			return recent[i].ID < recent[j].ID
		}
		return recent[i].LastActivity.After(recent[j].LastActivity)
	})

	// Build a lookup from order ID to active cook session ID.
	cookSessionByOrder := make(map[string]string, len(state.ActiveCooks))
	for _, cook := range state.ActiveCooks {
		cookSessionByOrder[cook.OrderID] = cook.SessionID
	}

	backlogIssues := readBacklog(runtimeDir)
	backlog := indexBacklog(backlogIssues)

	type stageRef struct {
		order string
		index int
	}
	heldFor := make(map[stageRef]string, len(state.HeldStages))
	for _, held := range state.HeldStages {
		heldFor[stageRef{held.OrderID, held.StageIndex}] = held.WriterID
	}

	orders := make([]Order, 0, len(projected.Orders))
	for _, order := range projected.Orders {
		activeSessionID := cookSessionByOrder[order.ID]
		stages := make([]Stage, 0, len(order.Stages))
		for i, stage := range order.Stages {
			s := Stage{
				TaskKey:         stage.TaskKey,
				Prompt:          stage.Prompt,
				Skill:           stage.Skill,
				Provider:        stage.Provider,
				Model:           stage.Model,
				Runtime:         stage.Runtime,
				Status:          stage.Status,
				Extra:           cloneRawMap(stage.Extra),
				SessionID:       stage.SessionID,
				Kind:            stage.Kind,
				ReviewRound:     stage.ReviewRound,
				StartedAt:       stage.StartedAt,
				CompletedAt:     stage.CompletedAt,
				Note:            stage.Note,
				SupersededBy:    stage.SupersededBy,
				EarlierAttempts: stageAttempts(stage.EarlierAttempts),
			}
			s.WaitingForWriter = heldFor[stageRef{order.ID, i}]
			// A dispatching stage has no attempt yet, but its cook already
			// has a session.
			if stageHoldsActiveSession(stage.Status) && activeSessionID != "" {
				s.SessionID = activeSessionID
			}
			// A requeued stage keeps its last run's end until its new run
			// ends; a live stage has not ended.
			if stageHoldsActiveSession(stage.Status) {
				s.CompletedAt = time.Time{}
			}
			stages = append(stages, s)
		}
		orders = append(orders, Order{
			ID:          order.ID,
			Title:       order.Title,
			Plan:        append([]string(nil), order.Plan...),
			Rationale:   order.Rationale,
			Stages:      stages,
			Status:      order.Status,
			Done:        orderDone(order.Status),
			CompletedAt: orderCompletedAt(order),
			Delivery:    buildDelivery(runtimeDir, order, backlog, proofStale),
			Driver:      driverView(order.Driver),
			Agents:      agentViews(order.Agents),
			Handover:    handoverFiles(runtimeDir, order.ID, order.Agents),
		})
	}

	sessions = appendOrderSessions(sessions, orders, costs, now)

	feedEvents := readSteerEvents(filepath.Join(runtimeDir, "control.ndjson"))
	loopEvents := readLoopEvents(runtimeDir)
	feedEvents = append(feedEvents, loopEvents...)
	sort.SliceStable(feedEvents, func(i, j int) bool {
		return feedEvents[i].At.Before(feedEvents[j].At)
	})

	return Snapshot{
		UpdatedAt:       now.UTC(),
		LoopState:       NormalizeLoopState(state.Status),
		Sessions:        sessions,
		Active:          active,
		Recent:          recent,
		Orders:          orders,
		Backlog:         unorderedBacklog(backlogIssues, projected.Orders),
		ActiveOrderIDs:  nonNilStrings(projected.ActiveOrderIDs),
		ActionNeeded:    nonNilStrings(projected.ActionNeeded),
		EventsBySession: map[string][]EventLine{},
		FeedEvents:      nonNilFeedEvents(feedEvents),
		TotalCostUSD:    totalCost(costs),
		SessionCosts:    costs,
		Mode:            projected.Mode,
		MaxConcurrency:  state.MaxConcurrency,
		Tracker:         TrackerView{Provider: state.Tracker.Provider, Label: state.Tracker.Label},
		Links:           LinksView{TrackerURL: state.Links.TrackerURL, RepoURL: state.Links.RepoURL},
		IssueCreates:    issueCreateViews(state.IssueCreates),
		Simulators:      simulatorsView(projected.Simulators),
	}, nil
}

// issueCreateViews converts the loop's New issue requests; never nil.
func issueCreateViews(creates []loop.IssueCreateStatus) []IssueCreateView {
	out := make([]IssueCreateView, 0, len(creates))
	for _, c := range creates {
		out = append(out, IssueCreateView{
			RequestID: c.RequestID,
			Status:    c.Status,
			Key:       c.Key,
			URL:       c.URL,
			Title:     c.Title,
			Error:     c.Error,
		})
	}
	return out
}

// stageHoldsActiveSession reports whether a stage with the given projected
// canonical status is the one its order's active cook is working on.
func stageHoldsActiveSession(status string) bool {
	switch state.StageLifecycleStatus(status) {
	case state.StageDispatching, state.StageRunning, state.StageReview:
		return true
	default:
		return false
	}
}

func stageAttempts(attempts []projection.AttemptProjection) []StageAttempt {
	if len(attempts) == 0 {
		return nil
	}
	out := make([]StageAttempt, 0, len(attempts))
	for _, a := range attempts {
		out = append(out, StageAttempt{
			AttemptID:   a.AttemptID,
			SessionID:   a.SessionID,
			Status:      a.Status,
			StartedAt:   a.StartedAt,
			CompletedAt: a.CompletedAt,
			Error:       a.Error,
		})
	}
	return out
}

func cloneRawMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	if len(src) == 0 {
		return nil
	}
	cloned := make(map[string]json.RawMessage, len(src))
	for key, value := range src {
		cloned[key] = append(json.RawMessage(nil), value...)
	}
	return cloned
}

// enrichActiveSession reads the session's event log and populates
// CurrentAction and ContextWindowUsagePct on the given Session.
func enrichActiveSession(reader *event.EventReader, sessionID string, session *Session) {
	events, err := reader.ReadSession(sessionID, event.EventFilter{})
	if err != nil || len(events) == 0 {
		return
	}

	var totalTokensIn int
	for _, ev := range events {
		switch ev.Type {
		case event.EventAction:
			label, body, _ := formatAction(ev.Payload)
			if body != "" {
				session.CurrentAction = label + " " + body
			}
		case event.EventCost:
			// Cost events are emitted from canonical result events.
			// Treat them as turn completion so stale prior action text does not
			// keep the UI in a perpetual "thinking" state after interrupts.
			session.CurrentAction = ""
			var cost struct {
				TokensIn int `json:"tokens_in"`
			}
			if json.Unmarshal(ev.Payload, &cost) == nil {
				totalTokensIn += cost.TokensIn
			}
		}
	}

	pct := float64(totalTokensIn) / defaultContextWindowTokens * 100
	if pct > 100 {
		pct = 100
	}
	session.ContextWindowUsagePct = pct
}

// NormalizeLoopState maps a raw loop state string to a canonical constant.
func NormalizeLoopState(value string) string {
	switch stringx.Normalize(value) {
	case "idle":
		return LoopStateIdle
	case "running":
		return LoopStateRunning
	case "paused":
		return LoopStatePaused
	case "draining":
		return LoopStateDraining
	default:
		return ""
	}
}

// nonNil helpers ensure slices marshal to [] instead of null in JSON.

func nonNilStrings(s []string) []string {
	if len(s) == 0 {
		return []string{}
	}
	return append([]string(nil), s...)
}

func nonNilFeedEvents(s []FeedEvent) []FeedEvent {
	if s == nil {
		return []FeedEvent{}
	}
	return s
}
