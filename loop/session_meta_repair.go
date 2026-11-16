package loop

import (
	"context"

	"github.com/angelocarasig/polaris/internal/stringx"
)

// runMonitorPass refreshes session meta.json files and applies monitor-side
// repairs. Best-effort: monitoring issues should not stop scheduling.
func (l *Loop) runMonitorPass(ctx context.Context) {
	if l.deps.Monitor == nil {
		return
	}
	if _, err := l.deps.Monitor.RunOnce(ctx, l.monitoredSessionIDs()); err != nil {
		l.logger.Warn("monitor run failed", "error", err)
	}
}

// liveSessionIDs are the sessions the loop runs: its cooks, its review
// drivers, its agents' sessions, the sessions it adopted at startup and an
// in-flight bootstrap. Only these may be signalled.
func (l *Loop) liveSessionIDs() []string {
	ids := append(l.adoptedSessionIDsSnapshot(), l.agentSessionIDs()...)
	for _, cook := range l.cooks.activeCooksByOrder {
		ids = append(ids, cook.session.ID())
	}
	for _, parked := range l.cooks.reviewDrivers {
		ids = append(ids, parked.session.ID())
	}
	if l.bootstrapInFlight != nil {
		ids = append(ids, l.bootstrapInFlight.session.ID())
	}
	return ids
}

// monitoredSessionIDs are the live sessions the monitor may stop once they
// say they finished: all but the drivers. A driver's finished turn does not
// end its session: the loop keeps a ready driver open for review and ends
// any other (enqueueTerminalActiveCompletions, keepOrEndDriver).
func (l *Loop) monitoredSessionIDs() []string {
	drivers := map[string]bool{}
	for _, cook := range l.cooks.activeCooksByOrder {
		if l.isSteerableDriver(cook) {
			drivers[cook.session.ID()] = true
		}
	}
	for _, parked := range l.cooks.reviewDrivers {
		drivers[parked.session.ID()] = true
	}
	var ids []string
	for _, id := range l.liveSessionIDs() {
		if !drivers[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

// enqueueTerminalActiveCompletions bridges monitor-derived terminal statuses
// back into loop stage completion handling when a process remains alive after
// writing a terminal canonical event. A stage whose completion is held for
// the order-branch writer has already finished, so it is skipped. A driver
// counts as finished only once its controller has seen its turn end, so a
// message just sent to a driver kept open for review is not taken for the
// end of the turn before it; a ready driver's session is left running for
// keepOrEndDriver to keep open.
func (l *Loop) enqueueTerminalActiveCompletions(ctx context.Context) error {
	for _, cook := range l.cooks.activeCooksByOrder {
		if _, held := l.cooks.heldCompletions[cook.orderID]; held {
			continue
		}
		driver := l.isSteerableDriver(cook)
		if driver && !cook.session.Controller().Idle() {
			continue
		}
		metaStatus, ok, err := l.readSessionStatus(cook.session.ID())
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		resultStatus, terminal := stageResultFromSessionMetaStatus(metaStatus)
		if !terminal {
			continue
		}
		l.logger.Info("session meta indicates terminal state; enqueueing completion",
			"order", cook.orderID,
			"session", cook.session.ID(),
			"status", metaStatus,
		)
		keep := driver && l.driverReady(cook)
		if resultStatus == StageResultCompleted && !isScheduleStage(cook.stage) && !keep {
			l.forwardToScheduler(cook, "session_repaired", "session emitted terminal result but stayed alive; auto-closing and advancing", nil)
		}
		l.enqueueCompletion(ctx, StageResult{
			OrderID:      cook.orderID,
			StageIndex:   cook.stageIndex,
			Attempt:      cook.attempt,
			Status:       resultStatus,
			SessionID:    cook.session.ID(),
			Generation:   cook.generation,
			IsSchedule:   isScheduleStage(cook.stage),
			WorktreeName: cook.worktreeName,
			WorktreePath: cook.worktreePath,
			CompletedAt:  l.deps.Now(),
		})
		if !keep {
			_ = cook.session.ForceKill()
		}
	}
	if l.bootstrapInFlight != nil {
		cook := l.bootstrapInFlight
		metaStatus, ok, err := l.readSessionStatus(cook.session.ID())
		if err != nil {
			return err
		}
		if ok {
			resultStatus, terminal := stageResultFromSessionMetaStatus(metaStatus)
			if terminal {
				l.logger.Info("bootstrap session meta indicates terminal state; enqueueing completion",
					"session", cook.session.ID(),
					"status", metaStatus,
				)
				l.enqueueCompletion(ctx, StageResult{
					OrderID:      cook.orderID,
					StageIndex:   cook.stageIndex,
					Attempt:      cook.attempt,
					Status:       resultStatus,
					SessionID:    cook.session.ID(),
					Generation:   cook.generation,
					IsSchedule:   isScheduleStage(cook.stage),
					IsBootstrap:  true,
					WorktreeName: cook.worktreeName,
					WorktreePath: cook.worktreePath,
					CompletedAt:  l.deps.Now(),
				})
				_ = cook.session.ForceKill()
			}
		}
	}
	return nil
}

func stageResultFromSessionMetaStatus(raw string) (StageResultStatus, bool) {
	switch stringx.Normalize(raw) {
	case "completed", "exited":
		return StageResultCompleted, true
	case "failed":
		return StageResultFailed, true
	case "killed", "cancelled", "canceled", "stopped":
		return StageResultCancelled, true
	default:
		return "", false
	}
}
