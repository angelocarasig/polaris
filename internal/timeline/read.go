package timeline

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The files the timeline reads, under the runtime directory. It only
// reads: Polaris need not be running.
const (
	snapshotFile   = "state.snapshot.json"
	controlAckFile = "control-ack.ndjson"
	loopEventsFile = "loop-events.ndjson"
	sessionsDir    = "sessions"
)

// scanLines calls fn with each non-empty line of the file at path. A file
// that is missing is no lines; a line too long for the buffer ends the
// scan, keeping what was read.
func scanLines(path string, fn func(line []byte)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		if line := scanner.Bytes(); len(strings.TrimSpace(string(line))) > 0 {
			fn(line)
		}
	}
}

// canonicalLine is one line of a session's canonical.ndjson.
type canonicalLine struct {
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
	CostUSD   float64   `json:"cost_usd"`
}

// sessionEvent is one line of a session's events.ndjson.
type sessionEvent struct {
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}

// sessionMeta is the part of a session's meta.json the timeline uses.
type sessionMeta struct {
	Status       string  `json:"status"`
	Model        string  `json:"model"`
	TotalCostUSD float64 `json:"total_cost_usd"`
}

// sessionFiles is what a session's directory holds, read once.
type sessionFiles struct {
	meta      sessionMeta
	canonical []canonicalLine
	events    []sessionEvent
	found     bool
}

func readSession(runtimeDir, sessionID string) sessionFiles {
	var s sessionFiles
	if sessionID == "" || strings.ContainsAny(sessionID, `/\`) {
		return s
	}
	dir := filepath.Join(runtimeDir, sessionsDir, sessionID)
	if data, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		s.found = true
		_ = json.Unmarshal(data, &s.meta)
	}
	scanLines(filepath.Join(dir, "canonical.ndjson"), func(line []byte) {
		var c canonicalLine
		if json.Unmarshal(line, &c) == nil && !c.Timestamp.IsZero() {
			s.found = true
			s.canonical = append(s.canonical, c)
		}
	})
	scanLines(filepath.Join(dir, "events.ndjson"), func(line []byte) {
		var e sessionEvent
		if json.Unmarshal(line, &e) == nil {
			s.events = append(s.events, e)
		}
	})
	sort.SliceStable(s.canonical, func(i, j int) bool { return s.canonical[i].Timestamp.Before(s.canonical[j].Timestamp) })
	return s
}

// controlAck is the part of a control-ack.ndjson line the timeline uses.
type controlAck struct {
	Action  string          `json:"action"`
	OrderID string          `json:"order_id"`
	AgentID string          `json:"agent_id"`
	Target  string          `json:"target"`
	Caller  string          `json:"caller"`
	Status  string          `json:"status"`
	Message string          `json:"message"`
	At      time.Time       `json:"at"`
	Result  json.RawMessage `json:"result"`
}

// ackResult is the part of an ack's result the timeline uses: an
// agent-spawn's order and agent, a sim-acquire's lease.
type ackResult struct {
	OrderID string `json:"order_id"`
	AgentID string `json:"agent_id"`
	LeaseID string `json:"lease_id"`
	Status  string `json:"status"`
	Name    string `json:"name"`
}

// loopEvent is one line of loop-events.ndjson.
type loopEvent struct {
	Type    string          `json:"type"`
	At      time.Time       `json:"at"`
	Payload json.RawMessage `json:"payload"`
}

// logLinePattern is a line of an order's log.md: "- <RFC 3339 time> text".
var logLinePattern = regexp.MustCompile(`^- (\d{4}-\d{2}-\d{2}T[0-9:.]+(?:Z|[+-]\d{2}:\d{2})) (.*)$`)

// logLine is one timestamped line of the order's log.md.
type logLine struct {
	At   time.Time
	Text string
}

func readLog(path string) []logLine {
	var lines []logLine
	scanLines(path, func(line []byte) {
		m := logLinePattern.FindStringSubmatch(strings.TrimSpace(string(line)))
		if m == nil {
			return
		}
		at, err := time.Parse(time.RFC3339Nano, m[1])
		if err != nil {
			return
		}
		lines = append(lines, logLine{At: at.UTC(), Text: m[2]})
	})
	return lines
}
