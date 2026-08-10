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
}

// toolCall is the part of a Claude Code hook's stdin JSON the handlers read.
type toolCall struct {
	CWD       string `json:"cwd"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
}

// path resolves the tool's file against the session's working directory.
func (in toolCall) path() string {
	p := strings.TrimSpace(in.ToolInput.FilePath)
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

// Run reads one hook event's JSON from r and writes its decision to w.
// Nothing is written when the tool call is fine.
func (h Hook) Run(ctx context.Context, event string, r io.Reader, w io.Writer) error {
	if event != EventPreToolUse && event != EventPostToolUse {
		return fmt.Errorf("unknown hook event %q: use %s or %s", event, EventPreToolUse, EventPostToolUse)
	}
	var in toolCall
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return fmt.Errorf("read %s hook input: %w", event, err)
	}

	var decision any
	if event == EventPreToolUse {
		if reason := h.denyWrite(in); reason != "" {
			var out preToolUseOutput
			out.HookSpecificOutput.HookEventName = "PreToolUse"
			out.HookSpecificOutput.PermissionDecision = "deny"
			out.HookSpecificOutput.PermissionDecisionReason = reason
			decision = out
		}
	} else if reason := h.checkEdit(ctx, in); reason != "" {
		decision = postToolUseOutput{Decision: "block", Reason: reason}
	}
	if decision == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(decision)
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

// checkEdit formats, then lints, the file an Edit or Write touched, and
// says why the agent must fix it, or "" when both pass.
func (h Hook) checkEdit(ctx context.Context, in toolCall) string {
	switch in.ToolName {
	case "Edit", "MultiEdit", "Write":
	default:
		return ""
	}
	path := in.path()
	if path == "" {
		return ""
	}
	steps := []struct{ name, command string }{
		{"format", h.Config.Format},
		{"lint", h.Config.Lint},
	}
	for _, step := range steps {
		if step.command == "" {
			continue
		}
		out, err := runShell(ctx, in.CWD, expandFiles(step.command, []string{path}))
		if err != nil {
			return fmt.Sprintf("%s failed on %s. Fix the cause in the code; do not silence the rule.\n%s",
				step.name, path, clip(out, err))
		}
	}
	return ""
}

// expandFiles replaces {files} in command with the shell-quoted paths.
func expandFiles(command string, files []string) string {
	quoted := make([]string, 0, len(files))
	for _, f := range files {
		quoted = append(quoted, shellx.Quote(f))
	}
	return strings.ReplaceAll(command, "{files}", strings.Join(quoted, " "))
}

func runShell(ctx context.Context, dir, command string) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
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
