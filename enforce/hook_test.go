package enforce

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// A check that runs past its time does not block the agent: the edit stands
// unchecked, and the agent is told so.
func TestPostToolUseTimeoutFailsOpen(t *testing.T) {
	dir := t.TempDir()
	h := Hook{Config: config.EnforceConfig{Lint: "sleep 5"}, Getenv: noEnv, Timeout: 300 * time.Millisecond}

	began := time.Now()
	out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "Edit", filepath.Join(dir, "a.swift")))
	if elapsed := time.Since(began); elapsed > 3*time.Second {
		t.Fatalf("hook took %v, want it cut at its timeout", elapsed)
	}
	var got struct {
		Decision           string `json:"decision"`
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Decision != "" {
		t.Fatalf("decision = %q, want no block", got.Decision)
	}
	if got.HookSpecificOutput.HookEventName != "PostToolUse" || !strings.Contains(got.HookSpecificOutput.AdditionalContext, "lint timed out") {
		t.Fatalf("output = %+v, want a note that lint timed out", got)
	}
}

func TestPostToolUseRunsEachCommandOnlyOnMatchingFiles(t *testing.T) {
	dir := t.TempDir()
	h := Hook{
		Config: config.EnforceConfig{
			Format:     "printf '%s\\n' {files} >> formatted.txt",
			FormatGlob: "App/**/*.swift",
			Lint:       "printf '%s\\n' {files} >> linted.txt",
			LintGlob:   "*.swift",
		},
		Getenv: noEnv,
	}
	deep := filepath.Join(dir, "App", "Screens", "Reader", "View.swift")
	top := filepath.Join(dir, "App", "View.swift")
	other := filepath.Join(dir, "Other", "View.swift")
	readme := filepath.Join(dir, "README.md")
	for _, f := range []string{deep, top, other, readme} {
		runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "Edit", f))
	}

	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
	if got, want := read("formatted.txt"), deep+"\n"+top+"\n"; got != want {
		t.Fatalf("formatted = %q, want %q", got, want)
	}
	if got, want := read("linted.txt"), deep+"\n"+top+"\n"+other+"\n"; got != want {
		t.Fatalf("linted = %q, want %q", got, want)
	}
}

// File names reach the shell quoted: a quote or a command substitution in a
// name is part of the name, never shell syntax.
func TestPostToolUseQuotesFileNames(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, `it's $(touch pwned) "quoted" ; touch pwned2.swift`)
	h := Hook{Config: config.EnforceConfig{Lint: "printf '%s\\n' {files} > seen.txt"}, Getenv: noEnv}

	if out := runHook(t, h, EventPostToolUse, hookInput(t, "PostToolUse", dir, "Write", file)); out != "" {
		t.Fatalf("output = %q, want none", out)
	}
	seen, err := os.ReadFile(filepath.Join(dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(seen) != file+"\n" {
		t.Fatalf("lint saw %q, want the one name %q", seen, file)
	}
	for _, name := range []string{"pwned", "pwned2.swift"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Fatalf("%s exists: the file name ran as a command", name)
		}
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

func TestSessionSettingsInstallTheHooks(t *testing.T) {
	raw := SessionSettings("/opt/polaris dev/polaris")
	settings := decodeSettings(t, raw)
	want := map[string][2]string{
		"PreToolUse":  {"Write|Edit|MultiEdit|NotebookEdit|Bash", "'/opt/polaris dev/polaris' enforce hook pre-tool-use"},
		"PostToolUse": {"Edit|MultiEdit|Write", "'/opt/polaris dev/polaris' enforce hook post-tool-use"},
		"Stop":        {"", "'/opt/polaris dev/polaris' enforce hook stop"},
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
		// The stop hook only reads state; the edit checks run format and lint.
		timeout := HookTimeout
		if event == "Stop" {
			timeout = stopHookTimeout
		}
		if got := entries[0].Hooks[0].Timeout; got != int(timeout.Seconds()) {
			t.Fatalf("%s timeout = %d, want %v", event, got, timeout)
		}
	}
	// The checks give up before Claude Code would kill the hook, so the hook
	// can still say they timed out.
	if checkTimeout >= HookTimeout {
		t.Fatalf("check timeout %v is not under the hook timeout %v", checkTimeout, HookTimeout)
	}
}

type decodedSettings struct {
	Model string            `json:"model"`
	Env   map[string]string `json:"env"`
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func decodeSettings(t *testing.T, raw string) decodedSettings {
	t.Helper()
	var s decodedSettings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatalf("decode settings %q: %v", raw, err)
	}
	return s
}

// TestMergeSettingsKeepsTheUsersAndAddsTheHooks merges a user's --settings
// with the enforcement hooks: every user setting and hook stays, and the
// enforcement hooks are always there.
func TestMergeSettingsKeepsTheUsersAndAddsTheHooks(t *testing.T) {
	user := `{"model":"claude-sonnet-5-5","env":{"A":"1"},"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-guard"}]}]}}`
	merged, err := MergeSettings(user, "/bin/polaris")
	if err != nil {
		t.Fatalf("MergeSettings: %v", err)
	}
	s := decodeSettings(t, merged)
	if s.Model != "claude-sonnet-5-5" || s.Env["A"] != "1" {
		t.Fatalf("settings = %+v, want the user's model and env kept", s)
	}
	pre := s.Hooks["PreToolUse"]
	if len(pre) != 2 || pre[0].Matcher != "Bash" || pre[0].Hooks[0].Command != "my-guard" ||
		pre[1].Matcher != PreToolUseMatcher || pre[1].Hooks[0].Command != "'/bin/polaris' enforce hook pre-tool-use" {
		t.Fatalf("PreToolUse = %+v, want the user's hook then the markdown hook", pre)
	}
	if post := s.Hooks["PostToolUse"]; len(post) != 1 || post[0].Hooks[0].Command != "'/bin/polaris' enforce hook post-tool-use" {
		t.Fatalf("PostToolUse = %+v, want the format and lint hook", post)
	}

	// Settings that turn every hook off would turn the enforcement hooks off
	// with them.
	if _, err := MergeSettings(`{"disableAllHooks":true}`, "/bin/polaris"); err == nil || !strings.Contains(err.Error(), "disableAllHooks") {
		t.Errorf("MergeSettings with disableAllHooks: err = %v, want it refused", err)
	}
	if _, err := MergeSettings(`{"disableAllHooks":false}`, "/bin/polaris"); err != nil {
		t.Errorf("MergeSettings with disableAllHooks false: %v", err)
	}

	for _, bad := range []string{`[]`, `not json`, `{"hooks":[]}`} {
		if _, err := MergeSettings(bad, "/bin/polaris"); err == nil {
			t.Errorf("MergeSettings(%q) accepted settings it cannot merge", bad)
		}
	}
}
