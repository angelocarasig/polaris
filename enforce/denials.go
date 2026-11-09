package enforce

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/agent"
)

// Denial is one tool call the PreToolUse hook refused, as recorded in the
// order's enforce.ndjson: who tried what, which rule refused it, and what
// the agent was told.
type Denial struct {
	At         time.Time `json:"at"`
	OrderID    string    `json:"order_id"`
	AgentID    string    `json:"agent_id"`
	Role       string    `json:"role"`
	TaskKey    string    `json:"task_key"`
	StageIndex string    `json:"stage_index"`
	SessionID  string    `json:"session_id"`
	Tool       string    `json:"tool"`
	// Rule is RuleSourceWrite, RuleGitWorktree, RuleSimulator or
	// RuleNewMarkdown.
	Rule   string `json:"rule"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// DenialsPath is where an order's refused tool calls are recorded, one
// JSON object per line, beside its plan and log.
func DenialsPath(runtimeDir, orderID string) string {
	return filepath.Join(agent.OrderDir(runtimeDir, orderID), "enforce.ndjson")
}

// recordDenial appends d to the order's denials. Each line is written in
// one append, so hooks of concurrent sessions do not interleave.
func recordDenial(runtimeDir string, d Denial) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	path := DenialsPath(runtimeDir, d.OrderID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ReadDenials returns the order's recorded denials, oldest first; none
// when nothing was refused. A line that does not parse is an error naming
// it.
func ReadDenials(runtimeDir, orderID string) ([]Denial, error) {
	f, err := os.Open(DenialsPath(runtimeDir, orderID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var denials []Denial
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var d Denial
		if err := json.Unmarshal([]byte(text), &d); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", DenialsPath(runtimeDir, orderID), line, err)
		}
		denials = append(denials, d)
	}
	return denials, scanner.Err()
}
