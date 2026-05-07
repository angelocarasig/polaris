package linear

import (
	"maps"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/tracker"
)

// stateNames maps Linear's conventional workflow state names, lowercased, to
// normalized states.
var stateNames = map[string]tracker.IssueState{
	"todo":        tracker.IssueTodo,
	"in progress": tracker.IssueInProgress,
	"in review":   tracker.IssueInReview,
	"merging":     tracker.IssueMerging,
	"rework":      tracker.IssueRework,
	"done":        tracker.IssueDone,
	"canceled":    tracker.IssueCancelled,
	"cancelled":   tracker.IssueCancelled,
	"duplicate":   tracker.IssueCancelled,
}

// stateTypes maps Linear's workflow state types to normalized states, for
// states whose name is not in stateNames.
var stateTypes = map[string]tracker.IssueState{
	"unstarted": tracker.IssueTodo,
	"started":   tracker.IssueInProgress,
	"completed": tracker.IssueDone,
	"canceled":  tracker.IssueCancelled,
	"backlog":   tracker.IssueOther,
	"triage":    tracker.IssueOther,
}

// normalizeState maps a Linear workflow state to a normalized state: by an
// override name first, then by the conventional name, then by its type.
// overrides maps normalized states to this workspace's Linear names. It never
// returns IssueBlocked, which comes from blocking relations instead.
//
// Overrides are tried in sorted key order, so two that name the same Linear
// state resolve the same way every time.
func normalizeState(name, stateType string, overrides map[string]string) tracker.IssueState {
	name = strings.TrimSpace(name)
	for _, normalized := range slices.Sorted(maps.Keys(overrides)) {
		if strings.EqualFold(overrides[normalized], name) {
			return tracker.IssueState(normalized)
		}
	}
	if state, ok := stateNames[strings.ToLower(name)]; ok {
		return state
	}
	if state, ok := stateTypes[strings.ToLower(strings.TrimSpace(stateType))]; ok {
		return state
	}
	return tracker.IssueOther
}

// approvalStates are the custom states approval needs: Linear has no
// workflow state type for them, so they must exist by name.
var approvalStates = []struct {
	state tracker.IssueState
	name  string
}{
	{tracker.IssueMerging, "Merging"},
	{tracker.IssueRework, "Rework"},
}
