package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/tracker"
	"github.com/gorilla/websocket"
)

// An issue-create is checked against the tracker limits before it is queued,
// and queued normalized: a title can never carry a newline to the loop.
func TestPostControlIssueCreate(t *testing.T) {
	s, dir := testServer(t)
	body := `{"id":"web-1","action":"issue-create","title":"Add dark mode\n2. [x] injected","description":"line one\r\nline two","labels":[" ui ","UI"],"priority":2}`
	resp := postControl(t, s, body)
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d (%s), want 200", resp.StatusCode, data)
	}
	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control.ndjson: %v", err)
	}
	var cmd loop.ControlCommand
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &cmd); err != nil {
		t.Fatalf("parse command: %v", err)
	}
	cmd.At = cmd.At.UTC()
	want := loop.ControlCommand{
		ID: "web-1", Action: "issue-create", Title: "Add dark mode 2. [x] injected",
		Description: "line one\nline two", Labels: []string{"ui"}, Priority: 2, At: cmd.At,
	}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %#v\nwant %#v", cmd, want)
	}
}

// A WebSocket message over the REST body cap closes that connection without
// queueing anything; the server keeps serving new connections.
func TestWSOversizedMessageClosesConnection(t *testing.T) {
	s, dir := testServer(t)
	ts := httptest.NewServer(s.httpServer.Handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws"

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial: %v", err)
	}
	defer conn.Close()
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}

	big := fmt.Sprintf(`{"type":"control","data":{"action":"issue-create","title":"t","description":%q}}`,
		strings.Repeat("x", wsReadLimit))
	if err := conn.WriteMessage(websocket.TextMessage, []byte(big)); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue // a snapshot or control_error reply may arrive first
		}
		var netErr interface{ Timeout() bool }
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatalf("connection still open after an oversized message")
		}
		break // closed by the server
	}
	if _, err := os.Stat(filepath.Join(dir, "control.ndjson")); !os.IsNotExist(err) {
		t.Fatalf("oversized message queued a command: %v", err)
	}

	again, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("server stopped accepting connections: %v", err)
	}
	defer again.Close()
	if _, _, err := again.ReadMessage(); err != nil {
		t.Fatalf("new connection read: %v", err)
	}
}

func TestPostControlIssueCreateRejects(t *testing.T) {
	s, dir := testServer(t)
	bodies := map[string]string{
		"empty title":      `{"action":"issue-create","title":"  "}`,
		"long title":       fmt.Sprintf(`{"action":"issue-create","title":%q}`, strings.Repeat("x", tracker.MaxTitleLength+1)),
		"long description": fmt.Sprintf(`{"action":"issue-create","title":"t","description":%q}`, strings.Repeat("x", tracker.MaxDescriptionLength+1)),
		"control in title": `{"action":"issue-create","title":"bell\u0007"}`,
		"bad priority":     `{"action":"issue-create","title":"t","priority":5}`,
		"bad request id":   `{"id":"a b","action":"issue-create","title":"t"}`,
	}
	for name, body := range bodies {
		resp := postControl(t, s, body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", name, resp.StatusCode)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "control.ndjson")); !os.IsNotExist(err) {
		t.Fatalf("control.ndjson exists after rejected creates: %v", err)
	}
}
