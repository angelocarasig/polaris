package timeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// rawCall is one tool call a session made, read from its raw.ndjson: the
// provider's own stream, which holds every tool's input and output.
type rawCall struct {
	ID    string
	At    time.Time
	Tool  string
	Input json.RawMessage
	// Command is a Bash call's command; Path a file tool's path.
	Command string
	Path    string
	// Done is when its result came; zero when none did.
	Done   time.Time
	Output string
	// Progress is the last heartbeat the provider sent while it ran.
	Progress time.Time
}

// rawSession is what a session's raw.ndjson records.
type rawSession struct {
	calls []rawCall
	cwd   string
	// results counts the turns that ended; turns sums their num_turns.
	results int
	turns   int
}

// rawLine is the part of a raw.ndjson line the timeline reads.
type rawLine struct {
	TS        time.Time `json:"_ts"`
	Type      string    `json:"type"`
	CWD       string    `json:"cwd"`
	NumTurns  int       `json:"num_turns"`
	ToolUseID string    `json:"tool_use_id"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"tool_use_result"`
}

// rawBlock is one content block of a message: a tool_use or tool_result.
type rawBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

func readRaw(runtimeDir, sessionID string) rawSession {
	var s rawSession
	if sessionID == "" || strings.ContainsAny(sessionID, `/\`) {
		return s
	}
	byID := map[string]int{}
	scanLines(filepath.Join(runtimeDir, sessionsDir, sessionID, "raw.ndjson"), func(line []byte) {
		var l rawLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		at := l.TS.UTC()
		switch l.Type {
		case "system":
			if s.cwd == "" && l.CWD != "" {
				s.cwd = l.CWD
			}
		case "result":
			s.results++
			s.turns += l.NumTurns
		case "tool_progress":
			id, _, _ := strings.Cut(l.ToolUseID, "-heartbeat")
			if i, ok := byID[id]; ok && at.After(s.calls[i].Progress) {
				s.calls[i].Progress = at
			}
		case "assistant", "user":
			var blocks []rawBlock
			if json.Unmarshal(l.Message.Content, &blocks) != nil {
				return
			}
			for _, bl := range blocks {
				switch bl.Type {
				case "tool_use":
					var in struct {
						Command      string `json:"command"`
						FilePath     string `json:"file_path"`
						NotebookPath string `json:"notebook_path"`
					}
					_ = json.Unmarshal(bl.Input, &in)
					byID[bl.ID] = len(s.calls)
					s.calls = append(s.calls, rawCall{
						ID: bl.ID, At: at, Tool: bl.Name, Input: bl.Input, Command: in.Command,
						Path: firstNonEmpty(in.FilePath, in.NotebookPath),
					})
				case "tool_result":
					i, ok := byID[bl.ToolUseID]
					if !ok {
						continue
					}
					s.calls[i].Done = at
					s.calls[i].Output = resultText(bl.Content, l.ToolUseResult)
				}
			}
		}
	})
	sort.SliceStable(s.calls, func(i, j int) bool { return s.calls[i].At.Before(s.calls[j].At) })
	return s
}

// resultText is a tool result's text: its content, a string or text
// blocks, and a Bash call's full stdout when the content was cut short.
func resultText(content, toolUseResult json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &blocks) == nil {
			parts := make([]string, 0, len(blocks))
			for _, b := range blocks {
				if b.Type == "text" {
					parts = append(parts, b.Text)
				}
			}
			text = strings.Join(parts, "\n")
		}
	}
	var bash struct {
		Stdout string `json:"stdout"`
	}
	if json.Unmarshal(toolUseResult, &bash) == nil && len(bash.Stdout) > len(text) {
		text = bash.Stdout + "\n" + text
	}
	return text
}

// recordedRuntimeDir is the runtime directory as the session's paths name
// it: its worktree's .polaris/state, so the timeline judges paths the same
// way on a copy of the runtime directory. runtimeDir when unknown.
func recordedRuntimeDir(runtimeDir, sessionID string) string {
	data, err := os.ReadFile(filepath.Join(runtimeDir, sessionsDir, sessionID, "spawn.json"))
	if err != nil {
		return runtimeDir
	}
	var spawn struct {
		WorktreePath string `json:"worktree_path"`
	}
	if json.Unmarshal(data, &spawn) != nil || spawn.WorktreePath == "" {
		return runtimeDir
	}
	polaris := filepath.Dir(filepath.Dir(filepath.Clean(spawn.WorktreePath)))
	if filepath.Base(polaris) != ".polaris" {
		return runtimeDir
	}
	return filepath.Join(polaris, "state")
}
