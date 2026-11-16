package loop

// cookTracker groups the fields that track active and adopted cooks.
type cookTracker struct {
	activeCooksByOrder map[string]*cookHandle
	adoptedTargets     map[string]string
	adoptedSessions    []string
	// heldCompletions are finished stages' results, by order, waiting for a
	// writer agent on the order branch to end before they are committed.
	heldCompletions map[string]StageResult
	// reviewDrivers are the drivers kept open, idle, after order ready, by
	// order: a steer reaches them while the order is in review, and the
	// order's next drive stage runs in them. They count against no limit.
	reviewDrivers map[string]*cookHandle
	// driverSteers are steers to drivers in review, by order, waiting for
	// the drive stage they added to dispatch.
	driverSteers map[string]*driverSteer
}

// driverSteer is a steer to the driver of an order in review.
type driverSteer struct {
	message string
	// recorded says the steer is already in the driver session's feed.
	recorded bool
}
