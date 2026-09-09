package loop

import (
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// The driver runs an order the scheduler gave a drive stage: one session
// per order, which runs the order's role agents through `polaris agent`
// and finishes with `polaris order ready`.
const (
	driveTaskKey = "drive"
	// driveModel and driveEffort are the driver's model and reasoning
	// effort, whatever the order's stage says.
	driveModel  = "claude-opus-5-5"
	driveEffort = "high"
)

// isDriveStage reports whether stage runs the driver.
func (l *Loop) isDriveStage(stage Stage) bool {
	if strings.EqualFold(strings.TrimSpace(stage.TaskKey), driveTaskKey) {
		return true
	}
	taskType, ok := l.registry.ByKey(stage.TaskKey)
	return ok && taskType.StageKind == state.StageKindDrive
}

// controlOrderReady records that the order's driver finished it. The drive
// stage completes when the driver's session ends.
func (l *Loop) controlOrderReady(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("order-ready has no order")
	}
	cook, ok := l.cooks.activeCooksByOrder[orderID]
	if !ok || cook.session == nil || !l.isDriveStage(cook.stage) {
		return fmt.Errorf("order %q has no running drive stage to finish", orderID)
	}
	if err := l.emitOrderEvent(ingest.EventDriverReady, reducer.DriverReadyPayload{OrderID: orderID, SessionID: cook.session.ID()}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// driverFinished reports whether the drive stage cook ran said, with
// `polaris order ready`, that its order is done.
func (l *Loop) driverFinished(cook *cookHandle) bool {
	driver := l.canonical.Orders[cook.orderID].Driver
	return driver != nil && driver.Status == state.AgentDone && cook.session != nil && driver.SessionID == cook.session.ID()
}
