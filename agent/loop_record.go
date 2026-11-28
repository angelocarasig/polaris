package agent

import "time"

// Kinds of LoopRecord.
const (
	// LoopRecordWarning is a warning or error the loop logged naming the
	// order.
	LoopRecordWarning = "warning"
	// LoopRecordReattached is a session the loop followed again after a
	// restart of Polaris.
	LoopRecordReattached = "reattached"
	// LoopRecordSimCloned is a simulator lease granted and cloned for one
	// of the order's holders. Canonical state drops a lease once it is
	// released, so this is how a timeline knows a request was granted.
	LoopRecordSimCloned = "sim-cloned"
	// LoopRecordCleanedUp is the cleanup of a done order's leftovers:
	// what it removed, kept and failed to remove.
	LoopRecordCleanedUp = "cleaned-up"
)

// LoopRecord is one line of an order's loop.ndjson (LoopRecordPath).
type LoopRecord struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
	// Attrs are the log record's attributes, as text: agent, session,
	// stage, error and the like.
	Attrs map[string]string `json:"attrs"`
}
