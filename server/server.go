package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/snapshot"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/skill"
	"github.com/angelocarasig/polaris/worktree"
)

//go:embed placeholder.html
var placeholderHTML []byte

// Options configures the HTTP server.
type Options struct {
	RuntimeDir string
	// WorktreesDir is the layout's worktrees directory (paths.Layout's
	// Worktrees), where the review diff finds each order's worktree. Empty
	// means review diffs are unavailable.
	WorktreesDir      string
	Addr              string // host:port, defaults to "127.0.0.1:0"
	Now               func() time.Time
	UI                fs.FS          // embedded SPA assets; nil = placeholder only
	Config            *config.Config // project config; nil = zero config
	LoopStateProvider LoopStateProvider
	// Metrics computes the dashboard's trust metrics; nil serves none.
	Metrics  MetricsSource
	Warnings []string
	Broker   *SessionEventBroker
}

type LoopStateProvider interface {
	State() loop.LoopState
}

// Server serves the web UI API.
type Server struct {
	runtimeDir   string
	worktreesDir string
	now          func() time.Time
	httpServer   *http.Server
	listener     net.Listener
	ws           *wsHub
	config       config.Config
	provider     LoopStateProvider
	metrics      MetricsSource
	warnings     []string
	ready        chan struct{}
}

// New creates a Server but does not start it. RuntimeDir is required: the
// websocket hub watches it recursively, so a guessed default could end up
// watching every worktree under .polaris/.
func New(opts Options) (*Server, error) {
	runtimeDir := strings.TrimSpace(opts.RuntimeDir)
	if runtimeDir == "" {
		return nil, errors.New("server: RuntimeDir is required")
	}
	addr := strings.TrimSpace(opts.Addr)
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	var cfg config.Config
	if opts.Config != nil {
		cfg = *opts.Config
	}

	broker := opts.Broker
	if broker == nil {
		broker = NewSessionEventBroker()
	}

	s := &Server{
		runtimeDir:   runtimeDir,
		worktreesDir: strings.TrimSpace(opts.WorktreesDir),
		now:          now,
		ws:           newWSHub(broker),
		config:       cfg,
		provider:     opts.LoopStateProvider,
		metrics:      opts.Metrics,
		warnings:     opts.Warnings,
		ready:        make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ws", s.handleWS)
	mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	mux.HandleFunc("GET /api/sessions/{id}/events", s.handleSessionEvents)
	mux.HandleFunc("POST /api/control", s.handleControl)
	mux.HandleFunc("GET /api/config", s.handleConfig)
	mux.HandleFunc("GET /api/reviews/{id}/diff", s.handleReviewDiff)
	mux.HandleFunc("GET /api/proof/{order}/{file}", s.handleProofFile)
	mux.HandleFunc("GET /api/orders/{order}/handover/{file}", s.handleHandover)
	mux.HandleFunc("GET /api/orders/{order}/agents/{agent}/{file}", s.handleAgentHandover)
	mux.HandleFunc("GET /api/orders/{order}/head", s.handleOrderHead)
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.Handle("GET /", uiOrPlaceholder(opts.UI))

	s.httpServer = &http.Server{
		Addr:    addr,
		Handler: corsMiddleware(mux),
	}
	return s, nil
}

// FindPort tries to listen on host at startPort, incrementing up to 10 times
// if busy. An empty host is 127.0.0.1. Returns the "host:PORT" that
// succeeded, or an error.
func FindPort(host string, startPort int) (string, error) {
	if host = strings.TrimSpace(host); host == "" {
		host = "127.0.0.1"
	}
	const maxAttempts = 10
	for i := 0; i < maxAttempts; i++ {
		addr := net.JoinHostPort(host, strconv.Itoa(startPort+i))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		ln.Close()
		return addr, nil
	}
	return "", fmt.Errorf("no available port in range %d-%d", startPort, startPort+maxAttempts-1)
}

// Start begins listening and serving. It starts the SSE file watcher in the
// background. Blocks until the server shuts down.
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	s.listener = ln
	close(s.ready)

	go s.ws.watchAndBroadcast(ctx, s.runtimeDir, s.now, s.provider, s.warnings)

	errCh := make(chan error, 1)
	go func() {
		if err := s.httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.httpServer.Shutdown(shutdownCtx)
		s.ws.Close()
		return nil
	case err := <-errCh:
		s.ws.Close()
		return err
	}
}

// Addr returns the listener address. Only valid after Start begins.
func (s *Server) Addr() string {
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// WaitReady blocks until the server is listening.
func (s *Server) WaitReady() { <-s.ready }

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	loopState := s.provider.State()
	snap, err := snapshot.LoadSnapshot(s.runtimeDir, s.now(), loopState)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	snap.Warnings = mergeWarnings(s.warnings, loopState.Warnings)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if strings.TrimSpace(sessionID) == "" {
		http.Error(w, "session ID missing", http.StatusBadRequest)
		return
	}
	events, err := snapshot.ReadSessionEvents(s.runtimeDir, sessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(events) == 0 {
		writeJSON(w, http.StatusOK, []snapshot.EventLine{})
		return
	}

	// Support ?after= for incremental fetches.
	if after := r.URL.Query().Get("after"); after != "" {
		ts, err := time.Parse(time.RFC3339Nano, after)
		if err == nil {
			filtered := make([]snapshot.EventLine, 0, len(events))
			for _, ev := range events {
				if ev.At.After(ts) {
					filtered = append(filtered, ev)
				}
			}
			events = filtered
		}
	}

	writeJSON(w, http.StatusOK, events)
}

// controlRequest is the JSON body for POST /api/control.
type controlRequest struct {
	ID       string `json:"id,omitempty"`
	Action   string `json:"action"`
	OrderID  string `json:"order_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Target   string `json:"target,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Value    string `json:"value,omitempty"`
	TaskKey  string `json:"task_key,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Skill    string `json:"skill,omitempty"`
	// Title, Description, Labels and Priority are an issue-create's new
	// issue.
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	Priority    int      `json:"priority,omitempty"`
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024) // 64KB limit

	var req controlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}

	result, err := s.processControl(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// controlLockWait bounds the wait for the loop's control lock; the loop
// holds it only while it reads the control file.
const controlLockWait = 10 * time.Second

// processControl validates and appends a control command. Shared by REST and WS.
func (s *Server) processControl(req controlRequest) (loop.ControlAck, error) {
	action := strings.TrimSpace(req.Action)
	if action == "" {
		return loop.ControlAck{}, fmt.Errorf("control action missing")
	}

	cmd, err := parseControlRequest(action, req)
	if err != nil {
		return loop.ControlAck{}, err
	}
	cmd.At = s.now().UTC()
	if strings.TrimSpace(cmd.ID) == "" {
		cmd.ID = fmt.Sprintf("web-%d", cmd.At.UnixNano())
	}

	ctx, cancel := context.WithTimeout(context.Background(), controlLockWait)
	defer cancel()
	if err := loop.AppendControlCommand(ctx, s.runtimeDir, cmd); err != nil {
		return loop.ControlAck{}, err
	}

	return loop.ControlAck{
		ID:     cmd.ID,
		Action: cmd.Action,
		Status: "ok",
		At:     cmd.At,
	}, nil
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	resolver := skill.Resolver{SearchPaths: s.config.Skills.Paths}
	taskTypes, err := resolver.DiscoverTaskTypes()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	names := make([]string, len(taskTypes))
	for i, t := range taskTypes {
		names[i] = t.Name
	}

	resp := map[string]any{
		"provider":   s.config.Routing.Defaults.Provider,
		"model":      s.config.Routing.Defaults.Model,
		"mode":       s.config.Mode,
		"task_types": names,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReviewDiff(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	delivery, ok := s.orderDelivery(id)
	if !ok {
		http.Error(w, "review not found", http.StatusNotFound)
		return
	}
	if s.worktreesDir == "" {
		http.Error(w, "review diff unavailable: worktrees directory not configured", http.StatusNotFound)
		return
	}
	// The order's stages share one worktree in the layout's worktrees
	// directory. The diff starts at the delivery's base, the main commit the
	// branch started from or was last rebased onto, so it shows what the PR
	// shows.
	path := filepath.Join(s.worktreesDir, loop.OrderWorktreeName(id))
	result, err := worktree.DiffWorktree(r.Context(), path, delivery.BaseSHA)
	if err != nil {
		switch {
		// The worktree is gone once the order is cleaned up.
		case strings.Contains(err.Error(), "worktree path not found"):
			http.Error(w, "worktree no longer available", http.StatusNotFound)
		case errors.Is(err, worktree.ErrInvalidBaseSHA):
			http.Error(w, "review diff unavailable: delivery base is not a commit sha", http.StatusInternalServerError)
		default:
			http.Error(w, "diff failed", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// uiOrPlaceholder returns a handler that serves the embedded SPA if ui is
// non-nil, falling back to a placeholder HTML page for unmatched paths.
// If ui is nil, all requests get the placeholder.
//
// For SPA client-side routing: "/" serves index.html, known files are served
// directly, and unknown paths fall back to index.html (client-side routing).
//
// index.html is served directly from memory rather than via http.FileServer,
// because FileServer redirects "/index.html" to "/" (causing a loop).
func uiOrPlaceholder(ui fs.FS) http.Handler {
	if ui == nil {
		return http.HandlerFunc(servePlaceholder)
	}

	// Read index.html once at startup.
	indexHTML, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		return http.HandlerFunc(servePlaceholder)
	}

	fileServer := http.FileServer(http.FS(ui))
	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/" || path == "" {
			serveIndex(w)
			return
		}
		// Check if the file exists in the embedded FS.
		f, err := ui.Open(path[1:]) // strip leading /
		if err != nil {
			// SPA fallback: serve index.html for client-side routing.
			serveIndex(w)
			return
		}
		f.Close()
		fileServer.ServeHTTP(w, r)
	})
}

func servePlaceholder(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(placeholderHTML)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// corsMiddleware allows requests from any localhost origin (dev).
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if isLocalhostOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalhostOrigin(origin string) bool {
	origin = stringx.Normalize(origin)
	if origin == "" {
		return false
	}
	return strings.HasPrefix(origin, "http://localhost:") ||
		strings.HasPrefix(origin, "http://127.0.0.1:") ||
		strings.HasPrefix(origin, "http://[::1]:")
}
