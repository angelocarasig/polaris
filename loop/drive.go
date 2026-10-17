package loop

import (
	"fmt"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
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

// driveBashTimeouts let one Bash call of the driver run 10 minutes, past
// Claude Code's 2-minute default, so a `polaris agent watch` call, which
// waits at most 9, finishes inside it.
var driveBashTimeouts = map[string]string{
	"BASH_DEFAULT_TIMEOUT_MS": "600000",
	"BASH_MAX_TIMEOUT_MS":     "600000",
}

// isDriveStage reports whether stage runs the driver.
func (l *Loop) isDriveStage(stage Stage) bool {
	if strings.EqualFold(strings.TrimSpace(stage.TaskKey), driveTaskKey) {
		return true
	}
	taskType, ok := l.registry.ByKey(stage.TaskKey)
	return ok && taskType.StageKind == state.StageKindDrive
}

// controlOrderReady records that the order's driver finished it. The drive
// stage completes when the driver's session ends. It refuses an order that
// is not finished: one with a live agent, with sub-branch commits the
// order branch lacks, with no proof registered since its drive stage
// began, or whose latest test results are stale at the head.
func (l *Loop) controlOrderReady(cmd ControlCommand) error {
	orderID := strings.TrimSpace(cmd.OrderID)
	if orderID == "" {
		return fmt.Errorf("order-ready has no order")
	}
	cook, ok := l.cooks.activeCooksByOrder[orderID]
	if !ok || cook.session == nil || !l.isDriveStage(cook.stage) {
		return fmt.Errorf("order %q has no running drive stage to finish", orderID)
	}
	if err := l.unfinishedWork(l.canonical.Orders[orderID], cook.stageIndex); err != nil {
		return err
	}
	if err := l.emitOrderEvent(ingest.EventDriverReady, reducer.DriverReadyPayload{OrderID: orderID, SessionID: cook.session.ID()}); err != nil {
		return err
	}
	return l.writeProjectionState()
}

// unfinishedWork says why order is not ready for review, or nil when it
// is: an agent still live, a sub-branch with commits the order branch
// lacks, no proof registered since the drive stage at stageIndex began, or
// test results stale at the head.
func (l *Loop) unfinishedWork(order state.OrderNode, stageIndex int) error {
	var live, unmerged []string
	for _, agent := range order.Agents {
		if agent.Status.IsLive() {
			live = append(live, fmt.Sprintf("%s (%s, %s)", agent.ID, agent.Role, agent.Status))
			continue
		}
		if l.agentWorkUnmerged(order, agent) {
			unmerged = append(unmerged, "polaris agent merge "+agent.ID)
		}
	}
	if len(live) > 0 {
		return fmt.Errorf("order %q has live agents: %s; wait for them to finish, or stop them, before order ready", order.OrderID, strings.Join(live, ", "))
	}
	if len(unmerged) > 0 {
		return fmt.Errorf("order %q has sub-branch commits not merged into the order branch; run %s", order.OrderID, strings.Join(unmerged, ", "))
	}
	if err := l.proofSince(order.OrderID, stageStart(order, stageIndex)); err != nil {
		return err
	}
	return l.staleTestResults(order.OrderID)
}

// staleTestResults refuses an order whose latest test results are stale at
// the order branch's head, by proof.Stale: code, tests or checks changed
// after the tests ran, as when the chronicler commits a check after the
// tester. An order with no test results has none to be stale.
func (l *Loop) staleTestResults(orderID string) error {
	dir, err := paths.New(l.projectDir).ProofState(orderID)
	if err != nil {
		return err
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return err
	}
	superseded := proof.Superseded(manifest.Items, nil)
	var latest *proof.ProofItem
	for i := range manifest.Items {
		item := &manifest.Items[i]
		if superseded[i] || item.Kind != proof.KindTests {
			continue
		}
		if latest == nil || item.CreatedAt.After(latest.CreatedAt) {
			latest = item
		}
	}
	if latest == nil {
		return nil
	}
	head, err := l.deps.Worktree.Head(orderWorktreeName(orderID))
	if err != nil {
		return fmt.Errorf("read order %q's head to check its test results: %w", orderID, err)
	}
	stale, err := proof.Stale(l.runtimeDir, proof.KindTests, latest.SHA, head)
	if !stale {
		return nil
	}
	why := "code, tests or checks changed after they ran"
	if err != nil {
		why = err.Error()
	}
	return fmt.Errorf("order %q's test results (%q, at %s) are stale at the order branch's head %s: %s; run the tester again on this head, then order ready",
		orderID, latest.Title, latest.SHA, head, why)
}

// agentWorkUnmerged reports whether agent worked on a sub-branch whose
// commits of its own are not on the order branch.
func (l *Loop) agentWorkUnmerged(order state.OrderNode, agent state.AgentNode) bool {
	if order.Delivery == nil || agent.Worktree == "" || agent.Branch == order.Delivery.Branch || agent.Discarded {
		return false
	}
	own, merged := l.subBranchWork(orderWorktreeName(order.OrderID), agent.Worktree, agent)
	return own && !merged
}

// stageStart is when the stage at index first started; zero when unknown.
func stageStart(order state.OrderNode, index int) time.Time {
	if index < 0 || index >= len(order.Stages) {
		return time.Time{}
	}
	var start time.Time
	for _, attempt := range order.Stages[index].Attempts {
		if !attempt.StartedAt.IsZero() && (start.IsZero() || attempt.StartedAt.Before(start)) {
			start = attempt.StartedAt
		}
	}
	return start
}

// proofSince refuses an order with no proof item registered at or after
// since, so a round never goes to review on an earlier round's proof.
func (l *Loop) proofSince(orderID string, since time.Time) error {
	dir, err := paths.New(l.projectDir).ProofState(orderID)
	if err != nil {
		return err
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return err
	}
	for _, item := range manifest.Items {
		if !item.CreatedAt.Before(since) {
			return nil
		}
	}
	return fmt.Errorf("order %q has no proof registered in this round; run the verifiers, which register it with polaris proof add, before order ready", orderID)
}

// driverUnfinished says why the drive stage cook ran has not finished its
// order, or "" when it has: its session said so with `polaris order
// ready`, and no agent of the order is live.
func (l *Loop) driverUnfinished(cook *cookHandle) string {
	order := l.canonical.Orders[cook.orderID]
	driver := order.Driver
	if driver == nil || driver.Status != state.AgentDone || cook.session == nil || driver.SessionID != cook.session.ID() {
		return "the driver's session ended without `polaris order ready`; the order is not done"
	}
	var live []string
	for _, agent := range order.Agents {
		if agent.Status.IsLive() {
			live = append(live, fmt.Sprintf("%s (%s, %s)", agent.ID, agent.Role, agent.Status))
		}
	}
	if len(live) > 0 {
		return "the driver's session ended with live agents: " + strings.Join(live, ", ") + "; the order is not done"
	}
	return ""
}
