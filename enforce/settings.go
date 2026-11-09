// Package enforce holds the checks Polaris runs inside every agent session
// and over the repository: Claude Code hooks that format and lint each
// edit, refuse new markdown files, source writes by roles that do not write
// code, worktrees Polaris does not own and simulators the caller does not
// lease, and the quick-fix ratchet. Rules here
// are code, so an agent cannot talk its way past them.
package enforce

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/angelocarasig/polaris/internal/shellx"
)

// Hook events, as `polaris enforce hook <event>` takes them.
const (
	EventPreToolUse  = "pre-tool-use"
	EventPostToolUse = "post-tool-use"
	// EventStop keeps an agent that has not reported, and a driver that has
	// not run `polaris order ready`, from ending its turn.
	EventStop = "stop"
)

// stopHookTimeout bounds the stop hook, which only reads state.
const stopHookTimeout = 10 * time.Second

// HookTimeout is how long Claude Code lets an enforcement hook run before
// killing it.
const HookTimeout = 120 * time.Second

// checkTimeout is how long format and lint get together. It ends before
// HookTimeout, so the hook is still alive to say the check timed out.
const checkTimeout = HookTimeout - 10*time.Second

// PreToolUseMatcher is the tools the pre-tool-use hook checks: file writes
// for source files and new markdown, and Bash for source writes, worktrees
// and simulators.
const PreToolUseMatcher = "Write|Edit|MultiEdit|NotebookEdit|Bash"

type settingsHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type settingsMatcher struct {
	Matcher string         `json:"matcher"`
	Hooks   []settingsHook `json:"hooks"`
}

// enforcementHooks are the hook entries per Claude Code event. Each runs
// polarisBin, the binary of the loop that started the session, so the hooks
// match its version.
func enforcementHooks(polarisBin string) map[string]settingsMatcher {
	hook := func(matcher, event string, timeout time.Duration) settingsMatcher {
		return settingsMatcher{
			Matcher: matcher,
			Hooks: []settingsHook{{
				Type:    "command",
				Command: shellx.Quote(polarisBin) + " enforce hook " + event,
				Timeout: int(timeout.Seconds()),
			}},
		}
	}
	return map[string]settingsMatcher{
		"PreToolUse":  hook(PreToolUseMatcher, EventPreToolUse, HookTimeout),
		"PostToolUse": hook("Edit|MultiEdit|Write", EventPostToolUse, HookTimeout),
		// Stop has no matcher; the hook lets every session but an agent's
		// and a driver's go.
		"Stop": hook("", EventStop, stopHookTimeout),
	}
}

// SessionSettings is the Claude Code --settings JSON that installs the
// enforcement hooks in a session.
func SessionSettings(polarisBin string) string {
	settings, err := MergeSettings("{}", polarisBin)
	if err != nil {
		panic("merge enforcement hooks into empty settings: " + err.Error())
	}
	return settings
}

// MergeSettings adds the enforcement hooks to user, a Claude Code settings
// JSON object, after any hooks it already has. A session takes one
// --settings, so this is how a user's settings and the hooks both apply.
func MergeSettings(user, polarisBin string) (string, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal([]byte(user), &settings); err != nil || settings == nil {
		return "", errors.New("settings are not a JSON object")
	}
	if raw, ok := settings["disableAllHooks"]; ok {
		var disabled bool
		if err := json.Unmarshal(raw, &disabled); err != nil || disabled {
			return "", errors.New("settings set disableAllHooks, which would turn the enforcement hooks off; remove it")
		}
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := settings["hooks"]; ok {
		if err := json.Unmarshal(raw, &hooks); err != nil || hooks == nil {
			return "", errors.New("settings hooks are not a JSON object of hook lists")
		}
	}
	for event, matcher := range enforcementHooks(polarisBin) {
		entry, err := json.Marshal(matcher)
		if err != nil {
			return "", fmt.Errorf("encode %s hook: %w", event, err)
		}
		hooks[event] = append(hooks[event], entry)
	}
	merged, err := json.Marshal(hooks)
	if err != nil {
		return "", fmt.Errorf("encode hooks: %w", err)
	}
	settings["hooks"] = merged
	out, err := json.Marshal(settings)
	if err != nil {
		return "", fmt.Errorf("encode settings: %w", err)
	}
	return string(out), nil
}
