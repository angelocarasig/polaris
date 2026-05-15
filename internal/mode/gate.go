package mode

import "github.com/angelocarasig/polaris/internal/state"

// Action names used by BlockedReason and the gate matrix.
const (
	ActionSchedule    = "schedule"
	ActionDispatch    = "dispatch"
	ActionAutoApprove = "auto_approve"
)

// ModeGate determines what actions are allowed in each run mode.
type ModeGate struct{}

// CanSchedule reports whether scheduling is allowed in the given mode.
// auto and supervised allow scheduling; manual does not.
func (ModeGate) CanSchedule(m state.RunMode) bool {
	return m != state.RunModeManual
}

// CanDispatch reports whether dispatch is allowed in the given mode.
// auto and supervised allow dispatch; manual does not.
func (ModeGate) CanDispatch(m state.RunMode) bool {
	return m != state.RunModeManual
}

// CanAutoApprove reports whether Polaris approves an order that reaches
// review without waiting for the tracker. Only auto mode does; supervised and
// manual mode wait for the user's approval.
func (ModeGate) CanAutoApprove(m state.RunMode) bool {
	return m == state.RunModeAuto
}

// BlockedReason returns a human-readable reason code explaining why the given
// action is blocked in the given mode. Returns an empty string if the action
// is not blocked.
func (g ModeGate) BlockedReason(m state.RunMode, action string) string {
	switch action {
	case ActionSchedule:
		if !g.CanSchedule(m) {
			return "manual mode requires explicit scheduling"
		}
	case ActionDispatch:
		if !g.CanDispatch(m) {
			return "manual mode requires explicit dispatch"
		}
	case ActionAutoApprove:
		if !g.CanAutoApprove(m) {
			switch m {
			case state.RunModeSupervised:
				return "supervised mode requires review approval"
			case state.RunModeManual:
				return "manual mode requires review approval"
			}
		}
	}
	return ""
}
