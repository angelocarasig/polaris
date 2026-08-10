// Package enforce holds the checks Polaris runs inside every agent session
// and over the repository: Claude Code hooks that format and lint each
// edit and refuse new markdown files, and the quick-fix ratchet. Rules here
// are code, so an agent cannot talk its way past them.
package enforce

import (
	"encoding/json"

	"github.com/angelocarasig/polaris/internal/shellx"
)

// Hook events, as `polaris enforce hook <event>` takes them.
const (
	EventPreToolUse  = "pre-tool-use"
	EventPostToolUse = "post-tool-use"
)

type settingsHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type settingsMatcher struct {
	Matcher string         `json:"matcher"`
	Hooks   []settingsHook `json:"hooks"`
}

// SessionSettings is the Claude Code --settings JSON that installs the
// enforcement hooks in a session. Each hook runs polarisBin, the binary of
// the loop that started the session, so the hooks match its version.
func SessionSettings(polarisBin string) string {
	hook := func(matcher, event string) []settingsMatcher {
		return []settingsMatcher{{
			Matcher: matcher,
			Hooks:   []settingsHook{{Type: "command", Command: shellx.Quote(polarisBin) + " enforce hook " + event}},
		}}
	}
	settings := map[string]map[string][]settingsMatcher{
		"hooks": {
			"PreToolUse":  hook("Write", EventPreToolUse),
			"PostToolUse": hook("Edit|MultiEdit|Write", EventPostToolUse),
		},
	}
	data, err := json.Marshal(settings)
	if err != nil {
		panic("marshal enforcement settings: " + err.Error())
	}
	return string(data)
}
