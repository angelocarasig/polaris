package enforce

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/shellx"
)

// maxHookOutput caps the command output a blocking message carries, so a
// noisy linter does not flood the agent's context.
const maxHookOutput = 8 * 1024

// Hook handles the Claude Code hook events Polaris installs in agent
// sessions.
type Hook struct {
	Config config.EnforceConfig
	// Getenv reads the session's environment.
	Getenv func(string) string
	// Timeout bounds format and lint together; zero means checkTimeout.
	Timeout time.Duration
	// RuntimeDir is the project's state directory, where the stop hook
	// reads the agent, the pre-tool-use hook reads simulator leases, and
	// denials are recorded.
	RuntimeDir string
	// Now stamps recorded denials; nil means time.Now.
	Now func() time.Time
}

// toolCall is the part of a Claude Code hook's stdin JSON the handlers read.
type toolCall struct {
	CWD       string `json:"cwd"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Command      string `json:"command"`
	} `json:"tool_input"`
}

// path resolves the tool's file against the session's working directory.
func (in toolCall) path() string {
	p := strings.TrimSpace(in.ToolInput.FilePath)
	if p == "" {
		p = strings.TrimSpace(in.ToolInput.NotebookPath)
	}
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(in.CWD, p)
}

type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

type postToolUseOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// postToolUseNote tells the agent something without blocking it.
type postToolUseNote struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// Run reads one hook event's JSON from r and writes its decision to w.
// Nothing is written when the tool call is fine.
func (h Hook) Run(ctx context.Context, event string, r io.Reader, w io.Writer) error {
	if event == EventStop {
		return h.runStop(r, w)
	}
	if event != EventPreToolUse && event != EventPostToolUse {
		return fmt.Errorf("unknown hook event %q: use %s, %s or %s", event, EventPreToolUse, EventPostToolUse, EventStop)
	}
	var in toolCall
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return fmt.Errorf("read %s hook input: %w", event, err)
	}

	var decision any
	if event == EventPreToolUse {
		if d := h.denyPreToolUse(in); d != nil {
			h.record(in, d)
			var out preToolUseOutput
			out.HookSpecificOutput.HookEventName = "PreToolUse"
			out.HookSpecificOutput.PermissionDecision = "deny"
			out.HookSpecificOutput.PermissionDecisionReason = d.reason
			decision = out
		}
	} else {
		switch found := h.checkEdit(ctx, in); {
		case found.block != "":
			decision = postToolUseOutput{Decision: "block", Reason: found.block}
		case found.note != "":
			var out postToolUseNote
			out.HookSpecificOutput.HookEventName = "PostToolUse"
			out.HookSpecificOutput.AdditionalContext = found.note
			decision = out
		}
	}
	if decision == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(decision)
}

// record keeps a denial in the order's enforce.ndjson, for the order's
// timeline and chronicler. A session outside an order records nothing, and
// a failed record never lets the tool call through.
func (h Hook) record(in toolCall, d *denial) {
	who := h.caller()
	if who.orderID == "" || h.RuntimeDir == "" {
		return
	}
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	err := recordDenial(h.RuntimeDir, Denial{
		At: now().UTC(), OrderID: who.orderID, AgentID: who.agentID, Role: who.role, TaskKey: who.taskKey,
		StageIndex: who.stageIndex, SessionID: who.sessionID, Tool: in.ToolName, Rule: d.rule, Target: d.target, Reason: d.reason,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "polaris: record denial for order %s: %v\n", who.orderID, err)
	}
}

// denyWrite says why a Write must not run, or "" when it may. A Write that
// creates a markdown file is refused unless the project or the agent's
// brief allows markdown, or the file is a handover under .polaris/state/.
func (h Hook) denyWrite(in toolCall) string {
	if in.ToolName != "Write" {
		return ""
	}
	path := in.path()
	if !isMarkdown(path) || h.Config.AllowMarkdown || h.Getenv("POLARIS_ALLOW_MD") == "1" {
		return ""
	}
	if strings.Contains(filepath.ToSlash(path), "/.polaris/state/") {
		return ""
	}
	if _, err := os.Stat(path); err == nil {
		return ""
	}
	return fmt.Sprintf("new markdown file %s refused: Polaris agents do not add markdown nobody asked for. "+
		"Put what you learned in code, a test or a check, and say the rest in your final message. "+
		"Editing a markdown file that already exists is allowed.", path)
}

func isMarkdown(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// editCheck is what checking an edit found: a reason to block the agent, or
// a note it should read without being blocked.
type editCheck struct {
	block, note string
}

// checkEdit formats, then lints, the file an Edit or Write touched, each
// only when the file matches the command's glob. A failure blocks the agent.
// Running out of time does not: the edit stands unchecked and the agent is
// told, since a slow tool is not the agent's mistake.
func (h Hook) checkEdit(ctx context.Context, in toolCall) editCheck {
	switch in.ToolName {
	case "Edit", "MultiEdit", "Write":
	default:
		return editCheck{}
	}
	path := in.path()
	if path == "" {
		return editCheck{}
	}
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = checkTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	steps := []struct{ name, command, glob string }{
		{"format", h.Config.Format, h.Config.FormatGlob},
		{"lint", h.Config.Lint, h.Config.LintGlob},
	}
	for _, step := range steps {
		if step.command == "" || !fileMatches(step.glob, path, in.CWD) {
			continue
		}
		out, err := runShell(ctx, in.CWD, expandFiles(step.command, []string{path}))
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return editCheck{note: fmt.Sprintf("%s timed out after %s on %s, so the edit was not checked. "+
				"Run it yourself before you finish.", step.name, timeout, path)}
		}
		if err != nil {
			return editCheck{block: fmt.Sprintf("%s failed on %s. Fix the cause in the code; do not silence the rule.\n%s",
				step.name, path, clip(out, err))}
		}
	}
	return editCheck{}
}

// fileMatches reports whether file is one a command with glob runs on. An
// empty glob takes every file. A glob with a slash matches the path from
// the session's directory, so a file outside it never matches one.
func fileMatches(glob, file, dir string) bool {
	if glob == "" {
		return true
	}
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		rel = file
	}
	rel = filepath.ToSlash(rel)
	if strings.Contains(glob, "/") && (rel == ".." || strings.HasPrefix(rel, "../")) {
		return false
	}
	return globMatch(glob, rel)
}

// expandFiles replaces {files} in command with the shell-quoted paths.
func expandFiles(command string, files []string) string {
	quoted := make([]string, 0, len(files))
	for _, f := range files {
		quoted = append(quoted, shellx.Quote(f))
	}
	return strings.ReplaceAll(command, "{files}", strings.Join(quoted, " "))
}

// runShell runs command with sh in dir. When ctx ends, the command's whole
// process group is killed, so a linter the shell started does not outlive
// the hook.
func runShell(ctx context.Context, dir, command string) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	killGroupOnCancel(cmd)
	// A child that keeps the output pipe open must not hold the hook past
	// its timeout.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// clip is a failed command's output, cut to maxHookOutput, or the error
// itself when the command printed nothing.
func clip(out string, err error) string {
	out = strings.TrimSpace(out)
	if out == "" {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Sprintf("(no output, exit status %d)", exit.ExitCode())
		}
		return err.Error()
	}
	if len(out) > maxHookOutput {
		out = out[:maxHookOutput] + "\n… output cut"
	}
	return out
}
