package state

import "slices"

// SupersededBy returns, for each stage, the index of the later stage that
// re-ran it, or -1. A stage is re-run by the next stage of the same task
// and review round when it ended without finishing a run of its own; every
// view of an order (the issue page, the sidebar, the tracker workpad) shows
// the re-run's row in its place.
func SupersededBy(stages []StageNode) []int {
	type task struct {
		key   string
		round int
	}
	by := make([]int, len(stages))
	rerunBy := make(map[task]int, len(stages))
	for i := len(stages) - 1; i >= 0; i-- {
		by[i] = -1
		stage := stages[i]
		if stage.TaskKey == "" {
			continue
		}
		t := task{stage.TaskKey, stage.ReviewRound}
		if later, ok := rerunBy[t]; ok && EndedWithoutRun(stage) {
			by[i] = later
			continue
		}
		rerunBy[t] = i
	}
	return by
}

// EndedWithoutRun reports a stage that is over but never finished a run of
// its own: it failed, was skipped or cancelled, or was marked completed
// with no completed attempt, as ALE-9's phantom verify-ios was.
func EndedWithoutRun(stage StageNode) bool {
	switch stage.Status {
	case StageFailed, StageSkipped, StageCancelled:
		return true
	case StageCompleted:
		return !slices.ContainsFunc(stage.Attempts, func(a AttemptNode) bool {
			return a.Status == AttemptCompleted
		})
	default:
		return false
	}
}
