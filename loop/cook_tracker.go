package loop

// cookTracker groups the fields that track active and adopted cooks.
type cookTracker struct {
	activeCooksByOrder map[string]*cookHandle
	adoptedTargets     map[string]string
	adoptedSessions    []string
}
