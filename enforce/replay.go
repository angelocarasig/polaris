package enforce

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
)

// Caller is a recorded session's caller, as the pre-tool-use hook would
// have read it from the session's environment.
type Caller struct {
	OrderID, AgentID, Role, TaskKey, Scratch string
}

// Refusal is why the pre-tool-use hook refuses a tool call: its rule, what
// the call targeted and the reason the agent is told.
type Refusal struct {
	Rule, Target, Reason string
}

// ReplayInput is the part of a recorded tool call's input the rules read.
type ReplayInput struct {
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Command      string `json:"command"`
}

// Replay applies the pre-tool-use hook's rules to a tool call a session
// already made, so calls from before the hook existed, or that it never
// saw, can be judged: source writes, git worktree changes and simulators
// not leased to the caller, with leases those held when the call ran. The
// new-markdown rule depends on the files present at the time and is not
// replayed. ok is false when the hook would have let it run.
func Replay(cfg config.EnforceConfig, who Caller, tool, cwd string, input json.RawMessage, leases []state.SimLease) (Refusal, bool) {
	var in ReplayInput
	if json.Unmarshal(input, &in) != nil {
		return Refusal{}, false
	}
	h := Hook{Config: cfg}
	c := caller{orderID: who.OrderID, agentID: who.AgentID, role: who.Role, taskKey: who.TaskKey, scratch: who.Scratch}
	var d *denial
	switch tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		path := strings.TrimSpace(in.FilePath)
		if path == "" {
			path = strings.TrimSpace(in.NotebookPath)
		}
		if path != "" && !filepath.IsAbs(path) && cwd != "" {
			path = filepath.Join(cwd, path)
		}
		if h.guardsSource(c, path, false) {
			d = &denial{RuleSourceWrite, path, sourceWriteReason(c.role, tool+" of "+path)}
		}
	case "Bash":
		d = h.checkBash(c, in.Command, func() ([]state.SimLease, bool) { return leases, true })
	}
	if d == nil {
		return Refusal{}, false
	}
	return Refusal{Rule: d.rule, Target: d.target, Reason: d.reason}, true
}

// BashWrites is the first path a Bash command obviously writes that match
// accepts, read the way the source-write rule reads it (redirections, tee,
// cp and mv, in-place edits, scripts that open a file for writing), or "".
func BashWrites(command string, match func(path string) bool) string {
	return Hook{}.bashSourceWrite(parseShell(command), match)
}

// IsSource reports whether path is a source file under cfg's source
// extensions, as the hook judges a write.
func IsSource(cfg config.EnforceConfig, path string) bool {
	return Hook{Config: cfg}.isSource(path)
}

// WritesSource reports whether role may write source files: student and
// tester agents, and stages without a role.
func WritesSource(agentID, role string) bool {
	return caller{agentID: agentID, role: role}.writesSource()
}
