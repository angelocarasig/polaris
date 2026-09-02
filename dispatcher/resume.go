package dispatcher

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ClaudeSessionID returns the Claude session a Polaris session ran, the ID
// `claude --resume` takes. Every event in the session's raw.ndjson carries
// it.
func ClaudeSessionID(runtimeDir, sessionID string) (string, error) {
	path := filepath.Join(runtimeDir, "sessions", sessionID, "raw.ndjson")
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read session %s raw stream: %w", sessionID, err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !strings.Contains(string(line), `"session_id"`) {
			continue
		}
		var event struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(line, &event) == nil && strings.TrimSpace(event.SessionID) != "" {
			return strings.TrimSpace(event.SessionID), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read session %s raw stream: %w", sessionID, err)
	}
	return "", fmt.Errorf("session %s raw stream names no claude session", sessionID)
}
