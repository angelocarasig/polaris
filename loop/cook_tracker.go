package loop

// cookTracker groups the fields that track active and adopted cooks.
type cookTracker struct {
	activeCooksByOrder map[string]*cookHandle
	adoptedTargets     map[string]string
	adoptedSessions    []string
	// heldCompletions are finished stages' results, by order, waiting for a
	// writer agent on the order branch to end before they are committed.
	heldCompletions map[string]StageResult
}
