package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
)

// handleHandover serves an order's plan.md or log.md, the driver's
// handover files, as markdown.
func (s *Server) handleHandover(w http.ResponseWriter, r *http.Request) {
	order := r.PathValue("order")
	if !s.knownOrder(order) {
		http.Error(w, "order not found", http.StatusNotFound)
		return
	}
	var path string
	switch r.PathValue("file") {
	case "plan":
		path = agent.PlanPath(s.runtimeDir, order)
	case "log":
		path = agent.LogPath(s.runtimeDir, order)
	default:
		http.Error(w, "handover file not found: an order has a plan and a log", http.StatusNotFound)
		return
	}
	serveMarkdown(w, path)
}

// handleAgentHandover serves one of an order's agents' brief.md or
// report.md as markdown. Only the order's own agents have files here.
func (s *Server) handleAgentHandover(w http.ResponseWriter, r *http.Request) {
	order, agentID := r.PathValue("order"), r.PathValue("agent")
	agents, ok := s.orderAgents(order)
	if !ok || !slices.ContainsFunc(agents, func(a state.AgentNode) bool { return a.ID == agentID }) {
		http.Error(w, "agent not found in this order", http.StatusNotFound)
		return
	}
	var path string
	switch r.PathValue("file") {
	case "brief":
		path = agent.BriefPath(s.runtimeDir, order, agentID)
	case "report":
		path = agent.ReportPath(s.runtimeDir, order, agentID)
	default:
		http.Error(w, "handover file not found: an agent has a brief and a report", http.StatusNotFound)
		return
	}
	serveMarkdown(w, path)
}

// handleOrderHead answers the commit the order branch's worktree is at, so
// the issue page fetches the live diff again only after an agent commits.
func (s *Server) handleOrderHead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("order")
	if _, ok := s.orderDelivery(id); !ok || s.worktreesDir == "" {
		http.Error(w, "order branch not found", http.StatusNotFound)
		return
	}
	path := filepath.Join(s.worktreesDir, loop.OrderWorktreeName(id))
	out, err := exec.CommandContext(r.Context(), "git", "-C", path, "rev-parse", "--verify", "HEAD").Output()
	if err != nil {
		http.Error(w, "order worktree no longer available", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"head": strings.TrimSpace(string(out))})
}

// orderAgents returns the order's agents from canonical state.
func (s *Server) orderAgents(order string) ([]state.AgentNode, bool) {
	if s.provider == nil || order == "" {
		return nil, false
	}
	for _, o := range s.provider.State().Projection.Orders {
		if o.ID == order {
			return o.Agents, true
		}
	}
	return nil, false
}

// serveMarkdown writes the file at path as markdown, never cached: handover
// files change as the order runs. A file not written yet is not found.
func serveMarkdown(w http.ResponseWriter, path string) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "handover file not written yet", http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, "handover file unreadable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
