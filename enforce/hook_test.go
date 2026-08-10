package enforce

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func hookInput(t *testing.T, event, cwd, tool, filePath string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"hook_event_name": event,
		"cwd":             cwd,
		"tool_name":       tool,
		"tool_input":      map[string]any{"file_path": filePath},
	})
	if err != nil {
		t.Fatalf("marshal hook input: %v", err)
	}
	return string(data)
}

func runHook(t *testing.T, h Hook, event, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := h.Run(context.Background(), event, strings.NewReader(input), &out); err != nil {
		t.Fatalf("Run(%s): %v", event, err)
	}
	return out.String()
}

func noEnv(string) string { return "" }

type preDecision struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

type postDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func TestPostToolUseRunsFormatThenLintOnTheTouchedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "View.swift")
	if err := os.WriteFile(file, []byte("let x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Hook{
		Config: config.EnforceConfig{
			Format: "printf 'formatted\\n' >> {files}",
			Lint:   "grep -q formatted {files}",
		},
		Getenv: noEnv,
	}

	if out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "Edit", file)); out != "" {
		t.Fatalf("output = %q, want none when lint passes", out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "formatted\n") {
		t.Fatalf("file = %q, want the formatter's change", data)
	}
}

func TestPostToolUseBlocksOnLintFailure(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "it's here.swift")
	h := Hook{
		Config: config.EnforceConfig{Lint: "printf '%s:3: line too long\\n' {files}; exit 2"},
		Getenv: noEnv,
	}

	out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "Write", file))
	var got postDecision
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Decision != "block" {
		t.Fatalf("decision = %q, want block", got.Decision)
	}
	for _, want := range []string{"lint failed", file + ":3: line too long"} {
		if !strings.Contains(got.Reason, want) {
			t.Fatalf("reason = %q, want it to contain %q", got.Reason, want)
		}
	}
}

func TestPostToolUseBlocksOnFormatFailureWithoutLinting(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "linted")
	h := Hook{
		Config: config.EnforceConfig{
			Format: "echo 'parse error' >&2; exit 1",
			Lint:   "touch " + marker,
		},
		Getenv: noEnv,
	}

	out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "MultiEdit", filepath.Join(dir, "a.swift")))
	var got postDecision
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Decision != "block" || !strings.Contains(got.Reason, "format failed") || !strings.Contains(got.Reason, "parse error") {
		t.Fatalf("decision = %+v, want a block with the formatter's output", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("lint ran after the formatter failed")
	}
}

func TestPostToolUseSkipsWithoutCommandsOrOtherTools(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	tests := []struct {
		name string
		cfg  config.EnforceConfig
		tool string
	}{
		{"no format or lint", config.EnforceConfig{}, "Edit"},
		{"tool that writes no file", config.EnforceConfig{Lint: "touch " + ran}, "Bash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Hook{Config: tt.cfg, Getenv: noEnv}
			if out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, tt.tool, filepath.Join(dir, "a.go"))); out != "" {
				t.Fatalf("output = %q, want none", out)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatal("a command ran")
			}
		})
	}
}

func TestPreToolUseNewMarkdown(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "README.md")
	if err := os.WriteFile(existing, []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowEnv := func(key string) string {
		if key == "POLARIS_ALLOW_MD" {
			return "1"
		}
		return ""
	}
	tests := []struct {
		name   string
		cfg    config.EnforceConfig
		getenv func(string) string
		tool   string
		path   string
		denied bool
	}{
		{"new markdown file", config.EnforceConfig{}, noEnv, "Write", filepath.Join(dir, "docs", "NOTES.md"), true},
		{"new markdown file by relative path", config.EnforceConfig{}, noEnv, "Write", "notes.markdown", true},
		{"existing markdown file", config.EnforceConfig{}, noEnv, "Write", existing, false},
		{"existing markdown file by relative path", config.EnforceConfig{}, noEnv, "Write", "README.md", false},
		{"allowed by the brief", config.EnforceConfig{}, allowEnv, "Write", filepath.Join(dir, "NOTES.md"), false},
		{"allowed by config", config.EnforceConfig{AllowMarkdown: true}, noEnv, "Write", filepath.Join(dir, "NOTES.md"), false},
		{"handover file in state", config.EnforceConfig{}, noEnv, "Write", filepath.Join(dir, ".polaris", "state", "orders", "ALE-9", "brief.md"), false},
		{"not markdown", config.EnforceConfig{}, noEnv, "Write", filepath.Join(dir, "main.go"), false},
		{"edit of markdown", config.EnforceConfig{}, noEnv, "Edit", filepath.Join(dir, "NOTES.md"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Hook{Config: tt.cfg, Getenv: tt.getenv}
			out := runHook(t, h, EventPreToolUse, hookInput(t, "PreToolUse", dir, tt.tool, tt.path))
			if !tt.denied {
				if out != "" {
					t.Fatalf("output = %q, want none", out)
				}
				return
			}
			var got preDecision
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("decode %q: %v", out, err)
			}
			d := got.HookSpecificOutput
			if d.HookEventName != "PreToolUse" || d.PermissionDecision != "deny" {
				t.Fatalf("decision = %+v, want a PreToolUse deny", d)
			}
			if !strings.Contains(d.PermissionDecisionReason, filepath.Base(tt.path)) {
				t.Fatalf("reason = %q, want it to name the file", d.PermissionDecisionReason)
			}
		})
	}
}

func TestHookRejectsUnknownEvent(t *testing.T) {
	h := Hook{Getenv: noEnv}
	err := h.Run(context.Background(), "session-start", strings.NewReader("{}"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), `unknown hook event "session-start"`) {
		t.Fatalf("err = %v, want unknown hook event", err)
	}
}

func TestSessionSettingsInstallBothHooks(t *testing.T) {
	raw := SessionSettings("/opt/polaris dev/polaris")
	var settings struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatalf("decode settings %q: %v", raw, err)
	}
	want := map[string][2]string{
		"PreToolUse":  {"Write", "'/opt/polaris dev/polaris' enforce hook pre-tool-use"},
		"PostToolUse": {"Edit|MultiEdit|Write", "'/opt/polaris dev/polaris' enforce hook post-tool-use"},
	}
	if len(settings.Hooks) != len(want) {
		t.Fatalf("hooks = %+v, want %d events", settings.Hooks, len(want))
	}
	for event, w := range want {
		entries := settings.Hooks[event]
		if len(entries) != 1 || entries[0].Matcher != w[0] || len(entries[0].Hooks) != 1 ||
			entries[0].Hooks[0].Type != "command" || entries[0].Hooks[0].Command != w[1] {
			t.Fatalf("%s = %+v, want matcher %q running %q", event, entries, w[0], w[1])
		}
	}
}
