package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/snapshot"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/gorilla/websocket"
)

type staticProvider struct {
	state loop.LoopState
}

func (p *staticProvider) State() loop.LoopState { return p.state }

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()

	broker := NewSessionEventBroker()
	fixed := time.Date(2026, 2, 25, 12, 0, 0, 0, time.UTC)
	s, err := New(Options{
		RuntimeDir:        dir,
		Addr:              "127.0.0.1:0",
		Now:               func() time.Time { return fixed },
		LoopStateProvider: &staticProvider{state: loop.LoopState{Status: "running"}},
		Broker:            broker,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, dir
}

func TestNewRequiresRuntimeDir(t *testing.T) {
	for _, runtimeDir := range []string{"", "   "} {
		s, err := New(Options{RuntimeDir: runtimeDir})
		if err == nil {
			t.Fatalf("New(RuntimeDir=%q) error = nil, want error", runtimeDir)
		}
		if err.Error() != "server: RuntimeDir is required" {
			t.Fatalf("New(RuntimeDir=%q) error = %q, want %q", runtimeDir, err, "server: RuntimeDir is required")
		}
		if s != nil {
			t.Fatalf("New(RuntimeDir=%q) server = %v, want nil", runtimeDir, s)
		}
	}
}

func TestGetSnapshot(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/snapshot", nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json", ct)
	}

	var snap snapshot.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.UpdatedAt.IsZero() {
		t.Fatal("expected non-zero updated_at")
	}
}

func TestGetSessionEvents(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/sessions/nonexistent/events", nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var events []snapshot.EventLine
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("event count = %d, want 0", len(events))
	}
}

func TestGetSessionEventsMissingSessionID(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/sessions/missing/events", nil)
	req.SetPathValue("id", " ")
	w := httptest.NewRecorder()
	s.handleSessionEvents(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	message := strings.TrimSpace(string(body))
	if message != "session ID missing" {
		t.Fatalf("message = %q, want %q", message, "session ID missing")
	}
	assertFailureStateMessage(t, message)
}

func TestPostControl(t *testing.T) {
	s, dir := testServer(t)

	body := strings.NewReader(`{"action":"pause"}`)
	req := httptest.NewRequest("POST", "/api/control", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var ack loop.ControlAck
	if err := json.NewDecoder(resp.Body).Decode(&ack); err != nil {
		t.Fatalf("decode ack: %v", err)
	}
	if ack.Action != "pause" {
		t.Fatalf("action = %q, want pause", ack.Action)
	}
	if ack.Status != "ok" {
		t.Fatalf("status = %q, want ok", ack.Status)
	}
	if ack.ID == "" {
		t.Fatal("expected non-empty id")
	}
	if ack.Failure != nil {
		t.Fatalf("ack failure = %#v, want nil", ack.Failure)
	}

	// Verify the command was written.
	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control.ndjson: %v", err)
	}
	var cmd loop.ControlCommand
	if err := json.Unmarshal(data[:len(data)-1], &cmd); err != nil {
		t.Fatalf("parse command: %v", err)
	}
	if cmd.Action != "pause" {
		t.Fatalf("action = %q, want pause", cmd.Action)
	}
}

func TestPostControlPreservesProvidedID(t *testing.T) {
	s, dir := testServer(t)

	body := strings.NewReader(`{"id":"ui-cmd-1","action":"pause"}`)
	req := httptest.NewRequest("POST", "/api/control", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var ack loop.ControlAck
	if err := json.NewDecoder(resp.Body).Decode(&ack); err != nil {
		t.Fatalf("decode ack: %v", err)
	}
	if ack.ID != "ui-cmd-1" {
		t.Fatalf("ack id = %q, want ui-cmd-1", ack.ID)
	}

	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control.ndjson: %v", err)
	}
	var cmd loop.ControlCommand
	if err := json.Unmarshal(data[:len(data)-1], &cmd); err != nil {
		t.Fatalf("parse command: %v", err)
	}
	if cmd.ID != "ui-cmd-1" {
		t.Fatalf("command id = %q, want ui-cmd-1", cmd.ID)
	}
}

func TestPostControlMissingAction(t *testing.T) {
	s, _ := testServer(t)

	body := strings.NewReader(`{"order_id":"123"}`)
	req := httptest.NewRequest("POST", "/api/control", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	message := strings.TrimSpace(string(rawBody))
	if message != "control action missing" {
		t.Fatalf("message = %q, want %q", message, "control action missing")
	}
	assertFailureStateMessage(t, message)
}

func TestPostControlInvalidJSON(t *testing.T) {
	s, _ := testServer(t)

	body := strings.NewReader(`not json`)
	req := httptest.NewRequest("POST", "/api/control", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Result().StatusCode)
	}
}

func TestCORSHeaders(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/snapshot", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("CORS origin = %q, want http://localhost:5173", got)
	}
}

func TestCORSPreflight(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("OPTIONS", "/api/control", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
		t.Fatalf("allowed methods = %q, want POST in it", got)
	}
}

func TestCORSBlocksNonLocalhost(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/snapshot", nil)
	req.Header.Set("Origin", "https://evil.com")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected no CORS header for non-localhost, got %q", got)
	}
}

func TestWSConnection(t *testing.T) {
	s, _ := testServer(t)

	ts := httptest.NewServer(s.httpServer.Handler)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial: %v", err)
	}
	defer conn.Close()

	// Read the initial snapshot.
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read initial message: %v", err)
	}

	var envelope struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(msg, &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if envelope.Type != "snapshot" {
		t.Fatalf("type = %q, want snapshot", envelope.Type)
	}

	var snap snapshot.Snapshot
	if err := json.Unmarshal(envelope.Data, &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.UpdatedAt.IsZero() {
		t.Fatal("expected non-zero updated_at in WS snapshot")
	}
}

func TestWSHubDiffGating(t *testing.T) {
	broker := NewSessionEventBroker()
	hub := newWSHub(broker)
	dir := t.TempDir()

	fixed := time.Date(2026, 2, 25, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return fixed }

	provider := &staticProvider{state: loop.LoopState{Status: "running"}}

	sub := &mockSubscriber{}
	// Wrap mock as a wsClient-like subscriber via the hub's broadcast path.
	// Instead, test directly via loadAndBroadcast by adding a real wsClient.
	// Use a channel-based approach: add a fake wsClient with a buffered send channel.
	fakeSend := make(chan []byte, 16)
	fakeClient := &wsClient{
		send: fakeSend,
		hub:  hub,
	}
	hub.addClient(fakeClient)
	_ = sub // not used in this approach

	// First load should broadcast.
	hub.loadAndBroadcast(dir, now, provider, nil)
	select {
	case msg := <-fakeSend:
		if !strings.Contains(string(msg), `"type":"snapshot"`) {
			t.Fatalf("expected snapshot envelope, got %s", msg)
		}
	default:
		t.Fatal("expected broadcast on first load")
	}

	// Second load with same data should NOT broadcast (diff gating).
	hub.loadAndBroadcast(dir, now, provider, nil)
	select {
	case msg := <-fakeSend:
		t.Fatalf("expected no broadcast on unchanged data, got %s", msg)
	default:
		// Good, no message.
	}

	hub.removeClient(fakeClient)
}

func TestWSHubDiffGatingIgnoresActiveSessionClockDrift(t *testing.T) {
	broker := NewSessionEventBroker()
	hub := newWSHub(broker)
	dir := t.TempDir()

	nowAt := time.Date(2026, 2, 25, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return nowAt }

	provider := &staticProvider{
		state: loop.LoopState{
			Status: "running",
			ActiveCooks: []loop.CookSummary{
				{
					SessionID:   "s-1",
					OrderID:     "o-1",
					TaskKey:     "execute",
					DisplayName: "Cook 1",
					Status:      "running",
					StartedAt:   nowAt.Add(-10 * time.Second),
				},
			},
		},
	}

	fakeSend := make(chan []byte, 16)
	fakeClient := &wsClient{
		send: fakeSend,
		hub:  hub,
	}
	hub.addClient(fakeClient)

	// First load should broadcast.
	hub.loadAndBroadcast(dir, now, provider, nil)
	select {
	case <-fakeSend:
	default:
		t.Fatal("expected broadcast on first load")
	}

	// Advance time only. Without hash normalization this would rebroadcast
	// because active session duration/last_activity changed.
	nowAt = nowAt.Add(2 * time.Second)
	hub.loadAndBroadcast(dir, now, provider, nil)
	select {
	case msg := <-fakeSend:
		t.Fatalf("expected no broadcast on clock-only active session drift, got %s", msg)
	default:
	}

	hub.removeClient(fakeClient)
}

func TestWSClientCloseUnsubscribesAllSessions(t *testing.T) {
	broker := NewSessionEventBroker()
	hub := newWSHub(broker)
	client := &wsClient{
		send: make(chan []byte, 1),
		hub:  hub,
	}
	hub.addClient(client)
	broker.Subscribe("s1", client)
	broker.Subscribe("s2", client)

	client.Close()

	if len(broker.subscribers) != 0 {
		t.Fatalf("subscribers should be empty after close, got %d", len(broker.subscribers))
	}
}

func TestWSHubBroadcastDisconnectsSlowClients(t *testing.T) {
	broker := NewSessionEventBroker()
	hub := newWSHub(broker)
	client := &wsClient{
		send: make(chan []byte, 1),
		hub:  hub,
	}
	// Fill channel so Send returns false and triggers disconnect.
	client.send <- []byte(`{"type":"snapshot"}`)

	hub.addClient(client)
	broker.Subscribe("s1", client)
	hub.broadcastSnapshot([]byte(`{"type":"snapshot"}`))

	hub.mu.RLock()
	_, exists := hub.clients[client]
	hub.mu.RUnlock()
	if exists {
		t.Fatal("slow client should be removed from hub after failed send")
	}
	if len(broker.subscribers) != 0 {
		t.Fatalf("slow client should be unsubscribed from broker, got %d subscriptions", len(broker.subscribers))
	}
}

func TestWSSubscribeSessionEvents(t *testing.T) {
	s, dir := testServer(t)

	// Write some events to disk for backfill.
	sessionID := "test-session-1"
	sessionDir := filepath.Join(dir, "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	ev := event.Event{
		Type:      event.EventAction,
		Payload:   json.RawMessage(`{"tool":"read","message":"reading file"}`),
		Timestamp: time.Now(),
		SessionID: sessionID,
	}
	evData, _ := json.Marshal(ev)
	if err := os.WriteFile(filepath.Join(sessionDir, "events.ndjson"), append(evData, '\n'), 0o644); err != nil {
		t.Fatalf("write events: %v", err)
	}

	ts := httptest.NewServer(s.httpServer.Handler)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial: %v", err)
	}
	defer conn.Close()

	// Read and discard the initial snapshot.
	conn.ReadMessage()

	// Send subscribe.
	subMsg, _ := json.Marshal(map[string]string{
		"type":       "subscribe",
		"session_id": sessionID,
	})
	if err := conn.WriteMessage(websocket.TextMessage, subMsg); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}

	// Read backfill.
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read backfill: %v", err)
	}
	var backfill struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &backfill); err != nil {
		t.Fatalf("unmarshal backfill: %v", err)
	}
	if backfill.Type != "backfill" {
		t.Fatalf("type = %q, want backfill", backfill.Type)
	}
	if backfill.SessionID != sessionID {
		t.Fatalf("session_id = %q, want %q", backfill.SessionID, sessionID)
	}

	// Read subscribed ack.
	_, raw, err = conn.ReadMessage()
	if err != nil {
		t.Fatalf("read subscribed: %v", err)
	}
	var ack struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &ack); err != nil {
		t.Fatalf("unmarshal ack: %v", err)
	}
	if ack.Type != "subscribed" {
		t.Fatalf("type = %q, want subscribed", ack.Type)
	}
}

func TestWSControl(t *testing.T) {
	s, dir := testServer(t)

	ts := httptest.NewServer(s.httpServer.Handler)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial: %v", err)
	}
	defer conn.Close()

	// Read and discard the initial snapshot.
	conn.ReadMessage()

	// Send control command via WS.
	ctrlMsg, _ := json.Marshal(map[string]any{
		"type": "control",
		"data": map[string]string{
			"id":     "ui-ws-1",
			"action": "pause",
		},
	})
	if err := conn.WriteMessage(websocket.TextMessage, ctrlMsg); err != nil {
		t.Fatalf("write control: %v", err)
	}

	// Read control ack.
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read control ack: %v", err)
	}
	var ackEnv struct {
		Type string          `json:"type"`
		Data loop.ControlAck `json:"data"`
	}
	if err := json.Unmarshal(raw, &ackEnv); err != nil {
		t.Fatalf("unmarshal ack: %v", err)
	}
	if ackEnv.Type != "control_ack" {
		t.Fatalf("type = %q, want control_ack", ackEnv.Type)
	}
	if ackEnv.Data.Action != "pause" {
		t.Fatalf("action = %v, want pause", ackEnv.Data.Action)
	}
	if ackEnv.Data.ID != "ui-ws-1" {
		t.Fatalf("id = %q, want ui-ws-1", ackEnv.Data.ID)
	}
	if ackEnv.Data.Failure != nil {
		t.Fatalf("ack failure = %#v, want nil", ackEnv.Data.Failure)
	}

	// Verify the command was written to disk.
	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control.ndjson: %v", err)
	}
	var cmd loop.ControlCommand
	if err := json.Unmarshal(data[:len(data)-1], &cmd); err != nil {
		t.Fatalf("parse command: %v", err)
	}
	if cmd.Action != "pause" {
		t.Fatalf("action = %q, want pause", cmd.Action)
	}
	if cmd.ID != "ui-ws-1" {
		t.Fatalf("command id = %q, want ui-ws-1", cmd.ID)
	}
}

func TestIsLocalhostOrigin(t *testing.T) {
	cases := []struct {
		origin string
		want   bool
	}{
		{"http://localhost:5173", true},
		{"http://127.0.0.1:5173", true},
		{"http://[::1]:5173", true},
		{"https://evil.com", false},
		{"http://localhost.evil.com:5173", false},
		{"", false},
	}
	for _, tc := range cases {
		got := isLocalhostOrigin(tc.origin)
		if got != tc.want {
			t.Errorf("isLocalhostOrigin(%q) = %v, want %v", tc.origin, got, tc.want)
		}
	}
}

func TestPostControlEnqueue(t *testing.T) {
	s, dir := testServer(t)

	body := strings.NewReader(`{"action":"enqueue","order_id":"task-99","prompt":"Fix the bug","task_key":"execute","provider":"claude","model":"claude-opus-5-5"}`)
	req := httptest.NewRequest("POST", "/api/control", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}

	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control: %v", err)
	}
	var cmd loop.ControlCommand
	if err := json.Unmarshal(data[:len(data)-1], &cmd); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cmd.Action != "enqueue" {
		t.Fatalf("action = %q", cmd.Action)
	}
	if cmd.Prompt != "Fix the bug" {
		t.Fatalf("prompt = %q", cmd.Prompt)
	}
	if cmd.TaskKey != "execute" {
		t.Fatalf("task_key = %q", cmd.TaskKey)
	}
}

func TestGetIndex(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content-type = %q, want text/html", ct)
	}
}

func TestFindPort(t *testing.T) {
	addr, err := FindPort("", 0)
	if err != nil {
		t.Fatalf("FindPort(0): %v", err)
	}
	if addr == "" {
		t.Fatal("expected non-empty addr")
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("addr = %q, want 127.0.0.1:*", addr)
	}
}

func TestFindPortListensOnTheNetwork(t *testing.T) {
	addr, err := FindPort("0.0.0.0", 0)
	if err != nil {
		t.Fatalf("FindPort(0.0.0.0, 0): %v", err)
	}
	if !strings.HasPrefix(addr, "0.0.0.0:") {
		t.Fatalf("addr = %q, want 0.0.0.0:*", addr)
	}
}

func TestWebsocketAcceptsTheServersOwnOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin, host string
		want         bool
	}{
		{"", "192.168.1.5:3000", true},
		{"http://localhost:5173", "localhost:3000", true},
		{"http://192.168.1.5:3000", "192.168.1.5:3000", true},
		{"http://evil.example:3000", "192.168.1.5:3000", false},
		{"http://192.168.1.9:3000", "192.168.1.5:3000", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := wsUpgrader.CheckOrigin(r); got != tc.want {
			t.Errorf("CheckOrigin(origin %q, host %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}

func TestFindPortSkipsBusy(t *testing.T) {
	// Occupy a port, then verify FindPort skips it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port
	addr, err := FindPort("", port)
	if err != nil {
		t.Fatalf("FindPort(%d): %v", port, err)
	}
	// Should have found port+1 or later.
	if addr == fmt.Sprintf("127.0.0.1:%d", port) {
		t.Fatalf("FindPort returned the busy port %d", port)
	}
}

func TestSnapshotIncludesWarnings(t *testing.T) {
	dir := t.TempDir()
	fixed := time.Date(2026, 2, 25, 12, 0, 0, 0, time.UTC)

	s, err := New(Options{
		RuntimeDir:        dir,
		Addr:              "127.0.0.1:0",
		Now:               func() time.Time { return fixed },
		LoopStateProvider: &staticProvider{state: loop.LoopState{Status: "running"}},
		Warnings:          []string{"unknown runtime \"tmux\" (valid: process, sprites, cursor)"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/snapshot", nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var snap snapshot.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if len(snap.Warnings) != 1 {
		t.Fatalf("warnings count = %d, want 1", len(snap.Warnings))
	}
	if snap.Warnings[0] != "unknown runtime \"tmux\" (valid: process, sprites, cursor)" {
		t.Fatalf("warning = %q", snap.Warnings[0])
	}
}

func TestSessionEventsAfterFilter(t *testing.T) {
	s, _ := testServer(t)

	// No sessions exist, so events for any session should be empty.
	req := httptest.NewRequest("GET", "/api/sessions/cook-a/events?after=2026-02-25T00:00:00Z", nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var events []snapshot.EventLine
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("event count = %d, want 0", len(events))
	}
}

// proofSecret is written outside the proof directory; no proof request may
// ever return it.
const proofSecret = `{"secret":"outside-proof-dir"}`

// proofServer returns a test server whose canonical state knows order-1,
// with a proof directory holding a video and a screenshot, and a secret file
// outside it. It returns the server, the runtime dir and the video bytes.
func proofServer(t *testing.T) (*Server, string, []byte) {
	t.Helper()
	s, dir := testServer(t)
	s.provider = &staticProvider{state: loop.LoopState{
		Status: "running",
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{ID: "order-1", Status: "in_review"}},
		},
	}}

	proofDir := filepath.Join(dir, "proof", "order-1")
	if err := os.MkdirAll(proofDir, 0o755); err != nil {
		t.Fatal(err)
	}
	video := make([]byte, 1000)
	for i := range video {
		video[i] = byte(i % 251)
	}
	writeTestFile(t, filepath.Join(proofDir, "p-0a1b.mp4"), video)
	writeTestFile(t, filepath.Join(proofDir, "p-2c3d.png"), []byte("\x89PNG fake"))
	writeTestFile(t, filepath.Join(proofDir, "p-4e5f.sh"), []byte("#!/bin/sh\n"))
	writeTestFile(t, filepath.Join(dir, "secret.json"), []byte(proofSecret))
	if err := os.Symlink(filepath.Join(dir, "secret.json"), filepath.Join(proofDir, "link.json")); err != nil {
		t.Fatal(err)
	}

	// A proof directory for an order canonical state does not know.
	otherDir := filepath.Join(dir, "proof", "order-2")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(otherDir, "p-6a7b.png"), []byte("\x89PNG other"))
	return s, dir, video
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func serveProof(t *testing.T, s *Server, target string, header http.Header) (*http.Response, []byte) {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)
	resp := w.Result()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

// TestSnapshotProofURLsResolve checks that the proof URLs the snapshot hands
// the UI are served by the proof route.
func TestSnapshotProofURLsResolve(t *testing.T) {
	s, dir, _ := proofServer(t)
	s.provider = &staticProvider{state: loop.LoopState{
		Status: "running",
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{
				ID:       "order-1",
				Status:   "in_review",
				Delivery: &state.OrderDeliveryNode{Branch: "polaris/order-1", HeadSHA: "abc1234"},
			}},
		},
	}}
	manifest := `{"order_id":"order-1","items":[` +
		`{"id":"p-2c3d","kind":"screenshot","title":"Home","file":"p-2c3d.png","sha":"abc1234","created_at":"2026-11-29T09:00:00Z"}]}`
	writeTestFile(t, filepath.Join(dir, "proof", "order-1", "manifest.json"), []byte(manifest))

	resp, body := serveProof(t, s, "/api/snapshot", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status = %d, want 200", resp.StatusCode)
	}
	var snap snapshot.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if len(snap.Orders) != 1 || snap.Orders[0].Delivery == nil || len(snap.Orders[0].Delivery.Proof) != 1 {
		t.Fatalf("snapshot orders = %s, want one delivery order with one proof item", body)
	}
	item := snap.Orders[0].Delivery.Proof[0]
	if item.URL != "/api/proof/order-1/p-2c3d.png" || item.Stale || item.Superseded {
		t.Fatalf("proof item = %+v", item)
	}
	resp, body = serveProof(t, s, item.URL, nil)
	if resp.StatusCode != http.StatusOK || string(body) != "\x89PNG fake" {
		t.Fatalf("GET %s = %d %q, want the screenshot", item.URL, resp.StatusCode, body)
	}
}

func TestProofFileServesScreenshot(t *testing.T) {
	s, _, _ := proofServer(t)
	resp, body := serveProof(t, s, "/api/proof/order-1/p-2c3d.png", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if string(body) != "\x89PNG fake" {
		t.Fatalf("body = %q", body)
	}
}

func TestProofFileRangeRequest(t *testing.T) {
	s, _, video := proofServer(t)
	resp, body := serveProof(t, s, "/api/proof/order-1/p-0a1b.mp4", http.Header{"Range": {"bytes=100-199"}})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "video/mp4" {
		t.Fatalf("Content-Type = %q, want video/mp4", got)
	}
	if got := resp.Header.Get("Content-Range"); got != "bytes 100-199/1000" {
		t.Fatalf("Content-Range = %q, want bytes 100-199/1000", got)
	}
	if string(body) != string(video[100:200]) {
		t.Fatalf("range body mismatch: got %d bytes", len(body))
	}
}

func TestProofFileRejectsEscapes(t *testing.T) {
	s, dir, _ := proofServer(t)
	secretAbs := filepath.Join(dir, "secret.json")
	cases := []struct {
		name   string
		target string
	}{
		{"dot-dot", "/api/proof/order-1/../secret.json"},
		{"dot-dot twice", "/api/proof/order-1/../../secret.json"},
		{"encoded dot-dot", "/api/proof/order-1/%2e%2e/secret.json"},
		{"encoded dot-dot alone", "/api/proof/order-1/%2e%2e"},
		{"encoded dot-dot as file", "/api/proof/order-1/%2e%2e%2fsecret.json"},
		{"encoded dot-dot as order", "/api/proof/%2e%2e/secret.json"},
		{"absolute path", "/api/proof/order-1/" + strings.ReplaceAll(secretAbs, "/", "%2f")},
		{"absolute path unencoded", "/api/proof/order-1/" + secretAbs},
		{"symlink out of folder", "/api/proof/order-1/link.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := serveProof(t, s, tc.target, nil)
			// A path with extra segments misses the proof route and falls
			// through to the UI page; that is the only 200 allowed.
			if resp.StatusCode == http.StatusOK && !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
				t.Fatalf("status = 200 with Content-Type %q, want an error (body %q)", resp.Header.Get("Content-Type"), body)
			}
			if strings.Contains(string(body), "outside-proof-dir") {
				t.Fatalf("response leaked the secret file: %q", body)
			}
		})
	}
}

func TestProofFileRejectsUnknownOrderAndBadExtension(t *testing.T) {
	s, _, _ := proofServer(t)
	cases := []struct {
		name   string
		target string
		status int
	}{
		{"unknown order", "/api/proof/order-2/p-6a7b.png", http.StatusNotFound},
		{"bad extension", "/api/proof/order-1/p-4e5f.sh", http.StatusBadRequest},
		{"missing file", "/api/proof/order-1/p-ffff.png", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := serveProof(t, s, tc.target, nil)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d (body %q)", resp.StatusCode, tc.status, body)
			}
			if strings.Contains(string(body), "PNG") || strings.Contains(string(body), "#!/bin/sh") {
				t.Fatalf("response leaked file bytes: %q", body)
			}
			assertFailureStateMessage(t, string(body))
		})
	}
}

func assertFailureStateMessage(t *testing.T, message string) {
	t.Helper()
	isWordBoundary := func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}
	words := strings.FieldsFunc(strings.ToLower(message), isWordBoundary)
	for _, term := range []string{"must", "required", "requires", "expected"} {
		for _, word := range words {
			if word == term {
				t.Fatalf("message %q contains expectation-style term %q", message, term)
			}
		}
	}
}
