package loop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/ingest"
)

type PendingReviewItem struct {
	OrderID      string   `json:"order_id"`
	StageIndex   int      `json:"stage_index"`
	TaskKey      string   `json:"task_key,omitempty"`
	Title        string   `json:"title,omitempty"`
	Prompt       string   `json:"prompt,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Runtime      string   `json:"runtime,omitempty"`
	Skill        string   `json:"skill,omitempty"`
	Plan         []string `json:"plan,omitempty"`
	Rationale    string   `json:"rationale,omitempty"`
	WorktreeName string   `json:"worktree_name"`
	WorktreePath string   `json:"worktree_path"`
	SessionID    string   `json:"session_id,omitempty"`
	Reason       string   `json:"reason,omitempty"`
}

type pendingReviewFile struct {
	Items []PendingReviewItem `json:"items"`
}

func pendingReviewFilePath(runtimeDir string) string {
	return filepath.Join(runtimeDir, "pending-review.json")
}

func ReadPendingReview(runtimeDir string) ([]PendingReviewItem, error) {
	path := pendingReviewFilePath(runtimeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []PendingReviewItem{}, nil
		}
		return nil, err
	}

	var payload pendingReviewFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("pending review file unreadable at %s: %w", path, err)
	}
	if payload.Items == nil {
		return []PendingReviewItem{}, nil
	}
	return payload.Items, nil
}

func (l *Loop) parkPendingReview(cook *cookHandle, reason string) error {
	if err := l.requireCanonicalOrder(cook.orderID); err != nil {
		return err
	}
	if err := l.emitEventChecked(ingest.EventStageReviewParked, l.reviewPayloadForCook(cook, reason)); err != nil {
		return err
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	return l.syncPendingReviewProjection()
}

func (l *Loop) writePendingReview() error {
	items := make([]PendingReviewItem, 0, len(l.canonical.PendingReviews))
	for _, review := range l.canonical.PendingReviews {
		items = append(items, PendingReviewItem{
			OrderID:      review.OrderID,
			StageIndex:   review.StageIndex,
			TaskKey:      review.TaskKey,
			Title:        "",
			Prompt:       review.Prompt,
			Provider:     review.Provider,
			Model:        review.Model,
			Runtime:      review.Runtime,
			Skill:        review.Skill,
			Plan:         append([]string(nil), review.Plan...),
			WorktreeName: review.WorktreeName,
			WorktreePath: review.WorktreePath,
			SessionID:    review.SessionID,
			Reason:       review.Reason,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].OrderID < items[j].OrderID
	})
	payload := pendingReviewFile{Items: items}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return filex.WriteFileAtomic(pendingReviewFilePath(l.runtimeDir), append(data, '\n'))
}

func (l *Loop) loadPendingReview() error {
	next := make(map[string]*pendingReviewCook, len(l.canonical.PendingReviews))
	for _, review := range l.canonical.PendingReviews {
		id := strings.TrimSpace(review.OrderID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(review.WorktreeName)
		if name == "" {
			name = defaultPendingReviewWorktreeName(id, review.StageIndex, review.TaskKey)
		}
		next[id] = &pendingReviewCook{
			cookIdentity: cookIdentity{
				orderID:    id,
				stageIndex: review.StageIndex,
				stage: Stage{
					TaskKey:  strings.TrimSpace(review.TaskKey),
					Prompt:   strings.TrimSpace(review.Prompt),
					Skill:    strings.TrimSpace(review.Skill),
					Provider: strings.TrimSpace(review.Provider),
					Model:    strings.TrimSpace(review.Model),
					Runtime:  strings.TrimSpace(review.Runtime),
				},
				plan: append([]string(nil), review.Plan...),
			},
			worktreeName: name,
			worktreePath: strings.TrimSpace(review.WorktreePath),
			sessionID:    strings.TrimSpace(review.SessionID),
			reason:       strings.TrimSpace(review.Reason),
		}
	}
	l.cooks.pendingReview = next
	return nil
}

func defaultPendingReviewWorktreeName(orderID string, stageIndex int, taskKey string) string {
	name := cookBaseName(orderID, stageIndex, strings.TrimSpace(taskKey))
	if name == "" {
		return orderID
	}
	return name
}

// reconcilePendingReview removes pending review entries whose canonical order
// no longer exists.
func (l *Loop) reconcilePendingReview() error {
	if len(l.cooks.pendingReview) == 0 {
		return nil
	}
	pruned := false
	for id, review := range l.cooks.pendingReview {
		if _, ok := l.canonical.Orders[id]; ok {
			continue
		}
		l.logger.Warn("pruning stale pending review", "order", id)
		delete(l.cooks.pendingReview, id)
		stageIndex := 0
		if review != nil {
			stageIndex = review.stageIndex
		}
		if err := l.emitEventChecked(ingest.EventStageReviewRejected, map[string]any{
			"order_id":    id,
			"stage_index": stageIndex,
			"reason":      "order no longer exists",
		}); err != nil {
			return err
		}
		pruned = true
	}
	if pruned {
		return l.syncPendingReviewProjection()
	}
	return nil
}

func (l *Loop) syncPendingReviewProjection() error {
	if err := l.loadPendingReview(); err != nil {
		return err
	}
	return l.writePendingReview()
}

func (l *Loop) reviewPayloadForCook(cook *cookHandle, reason string) map[string]any {
	sessionID := ""
	if cook.session != nil {
		sessionID = cook.session.ID()
	}
	attemptID := ""
	if cook.attempt > 0 || cook.session != nil {
		attemptID = dispatchAttemptID(cook.orderID, cook.stageIndex, cook.attempt)
	}
	return map[string]any{
		"order_id":      cook.orderID,
		"stage_index":   cook.stageIndex,
		"attempt_id":    attemptID,
		"session_id":    sessionID,
		"worktree_name": cook.worktreeName,
		"worktree_path": cook.worktreePath,
		"reason":        reason,
		"task_key":      cook.stage.TaskKey,
		"prompt":        cook.stage.Prompt,
		"provider":      cook.stage.Provider,
		"model":         cook.stage.Model,
		"runtime":       cook.stage.Runtime,
		"skill":         cook.stage.Skill,
		"plan":          append([]string(nil), cook.plan...),
	}
}
