package proof

import "time"

// StageStarts maps a stage's task key to the start of its latest attempt.
type StageStarts map[string]time.Time

// Note records start for taskKey, keeping the latest. A task key used by
// several stages (a proof stage cloned into a later review round) keeps the
// latest start. An empty key or a zero start is ignored.
func (s StageStarts) Note(taskKey string, start time.Time) {
	if taskKey == "" || start.IsZero() {
		return
	}
	if start.After(s[taskKey]) {
		s[taskKey] = start
	}
}

// Superseded reports, for each item, whether a later run of the same stage
// replaced it. The PR body and the review UI both use it, so they show the
// same items. One run can hold several items, such as the screenshots of a
// single verify-ios stage, so items are superseded by runs, never by their
// siblings:
//
//   - Items of one (kind, stage) are grouped by the SHA they were registered
//     at, since a rerun usually follows a new commit (a revise stage or a
//     rebase). Only the newest item's SHA group is current.
//   - A rerun at the same SHA (a retry, a revise with nothing to commit, a
//     no-op rebase) is caught by time: an item registered before its stage's
//     latest attempt started is superseded, but only once that attempt has
//     registered an item of the same kind. Until then a running retry would
//     leave the stage with no current proof.
//
// items must be in registration order, as the manifest keeps them.
func Superseded(items []ProofItem, starts StageStarts) []bool {
	type group struct {
		kind  Kind
		stage string
	}
	latestSHA := make(map[group]string, len(items))
	rerun := make(map[group]bool, len(items))
	for _, item := range items {
		g := group{item.Kind, item.Stage}
		latestSHA[g] = item.SHA
		if start, ok := starts[item.Stage]; ok && !item.CreatedAt.Before(start) {
			rerun[g] = true
		}
	}
	out := make([]bool, len(items))
	for i, item := range items {
		g := group{item.Kind, item.Stage}
		start, ok := starts[item.Stage]
		replacedByRerun := ok && rerun[g] && item.CreatedAt.Before(start)
		out[i] = item.SHA != latestSHA[g] || replacedByRerun
	}
	return out
}
