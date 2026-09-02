package dispatcher

import (
	"os"
	"path/filepath"
	"testing"
)

// TestClaudeBaseArgsResumesAConversation passes --resume with the Claude
// session to continue, and nothing without one.
func TestClaudeBaseArgsResumesAConversation(t *testing.T) {
	args := claudeBaseArgs(DispatchRequest{Model: "m", ResumeSessionID: "1bfa1cb9-fd44-4e2a-a1b9-cbeade1a3f85"}, "")
	if !containsPair(args, "--resume", "1bfa1cb9-fd44-4e2a-a1b9-cbeade1a3f85") {
		t.Fatalf("args = %q, want --resume with the session", args)
	}
	for _, arg := range claudeBaseArgs(DispatchRequest{Model: "m"}, "") {
		if arg == "--resume" {
			t.Fatal("--resume without a session to resume")
		}
	}
}

func containsPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// TestClaudeSessionIDReadsTheRawStream finds Claude's own session ID in a
// Polaris session's raw.ndjson, which every Claude event carries.
func TestClaudeSessionIDReadsTheRawStream(t *testing.T) {
	runtimeDir := t.TempDir()
	dir := filepath.Join(runtimeDir, "sessions", "ale-9-20261130-071307-c1c5a3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `not json` + "\n" +
		`{"_ts":"2026-11-30T07:13:07Z","type":"system","subtype":"init","session_id":"1bfa1cb9-fd44-4e2a-a1b9-cbeade1a3f85"}` + "\n" +
		`{"type":"result","session_id":"1bfa1cb9-fd44-4e2a-a1b9-cbeade1a3f85"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "raw.ndjson"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ClaudeSessionID(runtimeDir, "ale-9-20261130-071307-c1c5a3")
	if err != nil || got != "1bfa1cb9-fd44-4e2a-a1b9-cbeade1a3f85" {
		t.Fatalf("ClaudeSessionID = %q, %v", got, err)
	}
	if _, err := ClaudeSessionID(runtimeDir, "missing"); err == nil {
		t.Fatal("a session with no raw stream has a Claude session ID")
	}
}
