package projection

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

type hashPayload struct {
	OrdersProjection []OrderProjection    `json:"orders_projection"`
	StateMarker      statever.StateMarker `json:"state_marker"`
	SnapshotView     SnapshotView         `json:"snapshot_view"`
	Version          ProjectionVersion    `json:"version"`
	GeneratedAt      time.Time            `json:"generated_at"`
}

// Project deterministically projects canonical state into all external views.
func Project(s state.State, modeState mode.ModeState) (ProjectionBundle, error) {
	generatedAt := projectionGeneratedAt(s, modeState)
	orders := projectOrders(s)
	activeOrderIDs := projectActiveOrderIDs(s)
	version := versionFromLastEventID(s.LastEventID)
	effectiveMode := modeState.EffectiveMode
	if effectiveMode == "" {
		effectiveMode = s.Mode
	}

	snapshot := SnapshotView{
		Orders:         cloneOrderProjections(orders),
		ActiveOrderIDs: append([]string(nil), activeOrderIDs...),
		ActionNeeded:   append([]string(nil), s.ActionNeeded...),
		Mode:           string(effectiveMode),
		ModeEpoch:      uint64(modeState.Epoch),
		SchemaVersion:  int(s.SchemaVersion),
		LastEventID:    s.LastEventID,
		GeneratedAt:    generatedAt,
		Simulators:     s.Simulators.Clone(),
	}

	bundle := ProjectionBundle{
		OrdersProjection: orders,
		StateMarker: statever.StateMarker{
			SchemaVersion: s.SchemaVersion,
			GeneratedAt:   generatedAt,
		},
		SnapshotView: snapshot,
		Version:      version,
		GeneratedAt:  generatedAt,
	}
	hash, err := ComputeHash(bundle)
	if err != nil {
		return ProjectionBundle{}, fmt.Errorf("project compute hash: %w", err)
	}
	bundle.Hash = hash
	return bundle, nil
}

// WriteProjectionFiles atomically writes orders.json and state.json.
func WriteProjectionFiles(dir string, bundle ProjectionBundle) error {
	ordersPath := filepath.Join(dir, ordersFileName)
	statePath := filepath.Join(dir, stateFileName)

	ordersData, err := json.MarshalIndent(legacyOrdersFileProjection(bundle), "", "  ")
	if err != nil {
		return fmt.Errorf("encode orders projection: %w", err)
	}
	if err := writeIfChanged(ordersPath, append(ordersData, '\n')); err != nil {
		return fmt.Errorf("write projected orders file: %w", err)
	}

	stateData, err := json.MarshalIndent(statever.StateMarker{
		SchemaVersion: bundle.StateMarker.SchemaVersion,
		GeneratedAt:   normalizeTime(bundle.StateMarker.GeneratedAt),
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state marker projection: %w", err)
	}
	if err := writeIfChanged(statePath, append(stateData, '\n')); err != nil {
		return fmt.Errorf("write projected state marker file: %w", err)
	}

	return nil
}

// writeIfChanged writes data to path atomically unless path already holds
// exactly data. The loop writes its projection at the end of every cycle,
// and a write to orders.json wakes the loop: writing unchanged bytes would
// start a cycle that writes them again, without end.
func writeIfChanged(path string, data []byte) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	return filex.WriteFileAtomic(path, data)
}

// ComputeHash returns a deterministic SHA-256 hash of projection content.
func ComputeHash(bundle ProjectionBundle) (ProjectionHash, error) {
	payload := hashPayload{
		OrdersProjection: cloneOrderProjections(bundle.OrdersProjection),
		StateMarker: statever.StateMarker{
			SchemaVersion: bundle.StateMarker.SchemaVersion,
			GeneratedAt:   normalizeTime(bundle.StateMarker.GeneratedAt),
		},
		SnapshotView: SnapshotView{
			Orders:         cloneOrderProjections(bundle.SnapshotView.Orders),
			ActiveOrderIDs: append([]string(nil), bundle.SnapshotView.ActiveOrderIDs...),
			ActionNeeded:   append([]string(nil), bundle.SnapshotView.ActionNeeded...),
			Mode:           bundle.SnapshotView.Mode,
			ModeEpoch:      bundle.SnapshotView.ModeEpoch,
			SchemaVersion:  bundle.SnapshotView.SchemaVersion,
			LastEventID:    bundle.SnapshotView.LastEventID,
			GeneratedAt:    normalizeTime(bundle.SnapshotView.GeneratedAt),
			Simulators:     bundle.SnapshotView.Simulators.Clone(),
		},
		Version:     bundle.Version,
		GeneratedAt: normalizeTime(bundle.GeneratedAt),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("projection hash payload encoding failed: %v", err)
	}
	sum := sha256.Sum256(data)
	return ProjectionHash(hex.EncodeToString(sum[:])), nil
}

func versionFromLastEventID(lastEventID string) ProjectionVersion {
	raw := strings.TrimSpace(lastEventID)
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return ProjectionVersion(n)
}

func projectOrders(s state.State) []OrderProjection {
	ordered := make([]state.OrderNode, 0, len(s.Orders))
	for _, order := range s.Orders {
		ordered = append(ordered, order)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Sequence == ordered[j].Sequence {
			return ordered[i].OrderID < ordered[j].OrderID
		}
		return ordered[i].Sequence < ordered[j].Sequence
	})

	orders := make([]OrderProjection, 0, len(ordered))
	for _, order := range ordered {
		orders = append(orders, OrderProjection{
			ID:        order.OrderID,
			Title:     order.Title,
			Plan:      append([]string(nil), order.Plan...),
			Rationale: order.Rationale,
			Stages:    projectStages(order.Stages),
			Status:    projectOrderStatus(order.Status),
			Delivery:  cloneDelivery(order.Delivery),
			Driver:    state.CloneDriver(order.Driver),
			Agents:    state.CloneAgents(order.Agents),
		})
	}
	return orders
}

func projectActiveOrderIDs(s state.State) []string {
	ordered := make([]state.OrderNode, 0, len(s.Orders))
	for _, order := range s.Orders {
		if order.Status.IsTerminal() {
			continue
		}
		ordered = append(ordered, order)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Sequence == ordered[j].Sequence {
			return ordered[i].OrderID < ordered[j].OrderID
		}
		return ordered[i].Sequence < ordered[j].Sequence
	})
	activeOrderIDs := make([]string, 0, len(ordered))
	for _, order := range ordered {
		activeOrderIDs = append(activeOrderIDs, order.OrderID)
	}
	return activeOrderIDs
}

func projectStages(stages []state.StageNode) []StageProjection {
	if len(stages) == 0 {
		return []StageProjection{}
	}
	projected := make([]StageProjection, 0, len(stages))
	for _, stage := range stages {
		extra := make(map[string]json.RawMessage, len(stage.Extra))
		for key, value := range stage.Extra {
			extra[key] = append(json.RawMessage(nil), value...)
		}
		if len(extra) == 0 {
			extra = nil
		}
		var startedAt, completedAt time.Time
		var note, sessionID string
		if n := len(stage.Attempts); n > 0 {
			last := stage.Attempts[n-1]
			startedAt = normalizeTime(last.StartedAt)
			completedAt = normalizeTime(last.CompletedAt)
			note = stageNote(stage.Status, last)
			sessionID = last.SessionID
		}
		projected = append(projected, StageProjection{
			TaskKey:     stage.TaskKey,
			Prompt:      stage.Prompt,
			Skill:       stage.Skill,
			Provider:    stage.Provider,
			Model:       stage.Model,
			Runtime:     stage.Runtime,
			Status:      projectStageStatus(stage.Status),
			Extra:       extra,
			ExtraPrompt: stage.ExtraPrompt,
			Kind:        string(stage.Kind),
			ReviewRound: stage.ReviewRound,
			StartedAt:   startedAt,
			CompletedAt: completedAt,
			Note:        note,
			SessionID:   sessionID,
		})
	}
	foldSupersededStages(stages, projected)
	return projected
}

// foldSupersededStages marks each stage a later stage re-ran, and gives the
// re-running stage the earlier attempts: those of the stages it superseded,
// then its own before the last.
func foldSupersededStages(stages []state.StageNode, projected []StageProjection) {
	for i, by := range state.SupersededBy(stages) {
		if by >= 0 {
			projected[i].SupersededBy = &by
		}
	}

	for i, stage := range stages {
		owner := i
		if by := projected[i].SupersededBy; by != nil {
			owner = *by
		}
		attempts := stage.Attempts
		if owner == i && len(attempts) > 0 {
			attempts = attempts[:len(attempts)-1]
		}
		for _, attempt := range attempts {
			projected[owner].EarlierAttempts = append(projected[owner].EarlierAttempts, AttemptProjection{
				AttemptID:   attempt.AttemptID,
				SessionID:   attempt.SessionID,
				Status:      string(attempt.Status),
				StartedAt:   normalizeTime(attempt.StartedAt),
				CompletedAt: normalizeTime(attempt.CompletedAt),
				Error:       strings.TrimSpace(attempt.Error),
			})
		}
	}
}

// stageNote is what a stage's last attempt says about where it stopped: its
// error once the stage failed, or why it was parked while it waits for a
// human. Other statuses have no note.
func stageNote(status state.StageLifecycleStatus, last state.AttemptNode) string {
	switch status {
	case state.StageFailed:
		return strings.TrimSpace(last.Error)
	case state.StageReview:
		return strings.TrimSpace(last.Reason)
	default:
		return ""
	}
}

func projectionGeneratedAt(s state.State, modeState mode.ModeState) time.Time {
	latest := time.Time{}
	updateLatest := func(t time.Time) {
		t = normalizeTime(t)
		if t.IsZero() {
			return
		}
		if latest.IsZero() || t.After(latest) {
			latest = t
		}
	}

	for _, order := range s.Orders {
		updateLatest(order.CreatedAt)
		updateLatest(order.UpdatedAt)
		for _, stage := range order.Stages {
			for _, attempt := range stage.Attempts {
				updateLatest(attempt.StartedAt)
				updateLatest(attempt.CompletedAt)
			}
		}
	}
	for _, transition := range modeState.Transitions {
		updateLatest(transition.AppliedAt)
	}

	return latest
}

func normalizeTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}

func projectOrderStatus(status state.OrderLifecycleStatus) string {
	return string(status)
}

func projectStageStatus(status state.StageLifecycleStatus) string {
	return string(status)
}

// CloneOrders deep-copies orders, every field of each: the loop publishes
// its state and hands each reader its own copy.
func CloneOrders(orders []OrderProjection) []OrderProjection {
	return cloneOrderProjections(orders)
}

func cloneOrderProjections(orders []OrderProjection) []OrderProjection {
	if len(orders) == 0 {
		return []OrderProjection{}
	}
	cloned := make([]OrderProjection, 0, len(orders))
	for _, order := range orders {
		stageCopy := make([]StageProjection, 0, len(order.Stages))
		for _, stage := range order.Stages {
			stageClone := stage
			if stage.Extra != nil {
				stageClone.Extra = make(map[string]json.RawMessage, len(stage.Extra))
				for key, value := range stage.Extra {
					stageClone.Extra[key] = append(json.RawMessage(nil), value...)
				}
			}
			stageClone.EarlierAttempts = append([]AttemptProjection(nil), stage.EarlierAttempts...)
			stageCopy = append(stageCopy, stageClone)
		}
		cloned = append(cloned, OrderProjection{
			ID:        order.ID,
			Title:     order.Title,
			Plan:      append([]string(nil), order.Plan...),
			Rationale: order.Rationale,
			Stages:    stageCopy,
			Status:    order.Status,
			Delivery:  cloneDelivery(order.Delivery),
			Driver:    state.CloneDriver(order.Driver),
			Agents:    state.CloneAgents(order.Agents),
		})
	}
	return cloned
}

func cloneDelivery(delivery *state.OrderDeliveryNode) *state.OrderDeliveryNode {
	if delivery == nil {
		return nil
	}
	out := *delivery
	out.ProofLinks = append([]state.ProofLink(nil), delivery.ProofLinks...)
	return &out
}

func legacyOrdersFileProjection(bundle ProjectionBundle) orderx.OrdersFile {
	orders := make([]orderx.Order, 0, len(bundle.OrdersProjection))
	for _, order := range bundle.OrdersProjection {
		if legacyOrderRemoves(order.Status) {
			continue
		}
		stages := make([]orderx.Stage, 0, len(order.Stages))
		for _, stage := range order.Stages {
			stages = append(stages, orderx.Stage{
				TaskKey:     stage.TaskKey,
				Prompt:      stage.Prompt,
				Skill:       stage.Skill,
				Provider:    stage.Provider,
				Model:       stage.Model,
				Runtime:     stage.Runtime,
				Status:      legacyStageStatus(stage.Status),
				Extra:       cloneRawMessageMap(stage.Extra),
				ExtraPrompt: stage.ExtraPrompt,
			})
		}
		orders = append(orders, orderx.Order{
			ID:        order.ID,
			Title:     order.Title,
			Plan:      append([]string(nil), order.Plan...),
			Rationale: order.Rationale,
			Stages:    stages,
			Status:    legacyOrderStatus(order.Status),
		})
	}
	return orderx.OrdersFile{
		GeneratedAt:  normalizeTime(bundle.GeneratedAt),
		Orders:       orders,
		ActionNeeded: append([]string(nil), bundle.SnapshotView.ActionNeeded...),
	}
}

func legacyOrderRemoves(status string) bool {
	return LegacyOrderHidden(canonicalOrderStatus(status))
}

func legacyOrderStatus(status string) orderx.OrderStatus {
	return LegacyOrderStatus(canonicalOrderStatus(status))
}

func legacyStageStatus(status string) orderx.StageStatus {
	return LegacyStageStatus(state.StageLifecycleStatus(strings.TrimSpace(status)))
}

func canonicalOrderStatus(status string) state.OrderLifecycleStatus {
	return state.OrderLifecycleStatus(strings.TrimSpace(status))
}

// LegacyOrderHidden reports whether an order with the canonical status is
// left out of the legacy orders view. It is the one rule shared by
// orders.json and the loop's canonical view.
func LegacyOrderHidden(status state.OrderLifecycleStatus) bool {
	switch status {
	case state.OrderCompleted, state.OrderCancelled:
		return true
	default:
		return false
	}
}

// LegacyOrderStatus maps a canonical order status to its legacy shape. It is
// the one mapping shared by orders.json and the loop's canonical view.
// Delivery statuses pass through unchanged.
func LegacyOrderStatus(status state.OrderLifecycleStatus) orderx.OrderStatus {
	switch status {
	case state.OrderFailed:
		return orderx.OrderStatusFailed
	case state.OrderCompleted, state.OrderCancelled:
		return orderx.OrderStatusCompleted
	case state.OrderInReview:
		return orderx.OrderStatusInReview
	case state.OrderLanding:
		return orderx.OrderStatusLanding
	default:
		return orderx.OrderStatusActive
	}
}

// LegacyStageStatus maps a canonical stage status to its legacy shape. It is
// the one mapping shared by orders.json and the loop's canonical view.
func LegacyStageStatus(status state.StageLifecycleStatus) orderx.StageStatus {
	switch status {
	case state.StageDispatching, state.StageRunning, state.StageReview:
		return orderx.StageStatusActive
	case state.StageCompleted:
		return orderx.StageStatusCompleted
	case state.StageFailed:
		return orderx.StageStatusFailed
	case state.StageSkipped, state.StageCancelled:
		return orderx.StageStatusCancelled
	default:
		return orderx.StageStatusPending
	}
}

func cloneRawMessageMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	if len(src) == 0 {
		return nil
	}
	cloned := make(map[string]json.RawMessage, len(src))
	for key, value := range src {
		cloned[key] = append(json.RawMessage(nil), value...)
	}
	return cloned
}
