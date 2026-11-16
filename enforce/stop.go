package enforce

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// stopInput is the part of a Stop hook's stdin JSON the handler reads.
type stopInput struct {
	// StopHookActive is set when Claude is already continuing because a
	// stop hook blocked its last stop.
	StopHookActive bool `json:"stop_hook_active"`
}

type stopOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// runStop keeps a live agent that has not registered a report from ending
// its turn, telling it its goal and criteria, and a driver whose session
// has not run `polaris order ready`. It lets every other session stop, and
// one already continuing because of this hook: Claude Code caps such
// continuations, Polaris resumes an agent whose session ends without a
// report, and a drive stage that ends without order ready fails.
func (h Hook) runStop(r io.Reader, w io.Writer) error {
	var in stopInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return fmt.Errorf("read %s hook input: %w", EventStop, err)
	}
	orderID := strings.TrimSpace(h.Getenv("POLARIS_ORDER_ID"))
	if in.StopHookActive || orderID == "" || h.RuntimeDir == "" {
		return nil
	}
	snapshot, err := reducer.ReadSnapshot(filepath.Join(h.RuntimeDir, "state.snapshot.json"))
	if err != nil {
		// Without state the hook cannot tell; the resume and the drive
		// stage's check still catch a session that ends too early.
		return nil
	}
	order := snapshot.State.Orders[orderID]
	agentID := strings.TrimSpace(h.Getenv("POLARIS_AGENT_ID"))
	if agentID == "" {
		if h.driverNotReady(order) {
			return json.NewEncoder(w).Encode(stopOutput{Decision: "block", Reason: agent.DriverNotReady()})
		}
		return nil
	}
	for _, a := range order.Agents {
		if a.ID != agentID {
			continue
		}
		if !a.Status.IsLive() || a.ReportPath != "" {
			return nil
		}
		return json.NewEncoder(w).Encode(stopOutput{Decision: "block", Reason: agent.GoalNotMet(a.Goal, a.Criteria)})
	}
	return nil
}

// driverNotReady reports whether this session runs a running drive stage
// of order and has not recorded `polaris order ready`. An earlier round's
// driver being done says nothing about this session. The stage is found by
// session rather than POLARIS_STAGE_INDEX: a driver kept open in review
// runs the order's later drive stages in the session it started with.
func (h Hook) driverNotReady(order state.OrderNode) bool {
	sessionID := strings.TrimSpace(h.Getenv("POLARIS_SESSION_ID"))
	if sessionID == "" {
		return false
	}
	running := false
	for _, stage := range order.Stages {
		if stage.Kind != state.StageKindDrive || stage.Status != state.StageRunning {
			continue
		}
		for _, attempt := range stage.Attempts {
			running = running || attempt.SessionID == sessionID
		}
	}
	if !running {
		return false
	}
	return order.Driver == nil || order.Driver.Status != state.AgentDone || order.Driver.SessionID != sessionID
}
