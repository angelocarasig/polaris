package loop

import (
	"context"

	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func (l *Loop) nextDispatchGeneration() uint64 {
	return l.dispatchGeneration.Add(1)
}

func (l *Loop) startSessionWatcher(ctx context.Context, cook *cookHandle, isBootstrap bool) {
	if cook == nil || cook.session == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	l.watcherWG.Add(1)
	l.watcherCount.Add(1)
	cook.released = make(chan struct{})
	go func(sessionID string, handle *cookHandle, released <-chan struct{}, watcherCtx context.Context) {
		defer l.watcherWG.Done()
		defer l.watcherCount.Add(-1)

		select {
		case <-released:
			// Its stage is done and the session kept open for review; the
			// loop watches it from here.
			return
		case <-handle.session.Done():
		case <-l.detaching:
			if loopruntime.Detachable(handle.session) {
				// The session runs on, detached; the next loop completes it.
				return
			}
			<-handle.session.Done()
		}
		result := StageResult{
			OrderID:      handle.orderID,
			StageIndex:   handle.stageIndex,
			Attempt:      handle.attempt,
			Status:       stageResultFromOutcome(handle.session.Outcome()),
			SessionID:    sessionID,
			Generation:   handle.generation,
			IsSchedule:   isScheduleStage(handle.stage),
			IsBootstrap:  isBootstrap,
			WorktreeName: handle.worktreeName,
			WorktreePath: handle.worktreePath,
			CompletedAt:  l.deps.Now(),
		}
		l.enqueueCompletion(watcherCtx, result)
	}(cook.session.ID(), cook, cook.released, ctx)
}

func stageResultFromOutcome(outcome loopruntime.SessionOutcome) StageResultStatus {
	switch outcome.Status {
	case loopruntime.StatusCompleted:
		return StageResultCompleted
	case loopruntime.StatusKilled, loopruntime.StatusCancelled:
		return StageResultCancelled
	default:
		return StageResultFailed
	}
}
