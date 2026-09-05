package enforce

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/reducer"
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
// its turn, telling it its goal and criteria. It lets every other session
// stop, and an agent already continuing because of this hook: Claude Code
// caps such continuations, and Polaris resumes an agent whose session ends
// without a report.
func (h Hook) runStop(r io.Reader, w io.Writer) error {
	var in stopInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return fmt.Errorf("read %s hook input: %w", EventStop, err)
	}
	agentID := strings.TrimSpace(h.Getenv("POLARIS_AGENT_ID"))
	orderID := strings.TrimSpace(h.Getenv("POLARIS_ORDER_ID"))
	if in.StopHookActive || agentID == "" || orderID == "" || h.RuntimeDir == "" {
		return nil
	}
	snapshot, err := reducer.ReadSnapshot(filepath.Join(h.RuntimeDir, "state.snapshot.json"))
	if err != nil {
		// Without state the hook cannot tell; the resume still catches an
		// agent that ends unreported.
		return nil
	}
	for _, a := range snapshot.State.Orders[orderID].Agents {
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
