package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
)

// proofContentTypes lists the proof file extensions the UI may fetch, each
// with the Content-Type it is served as. Anything else is refused.
var proofContentTypes = map[string]string{
	".mp4":  "video/mp4",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".md":   "text/markdown; charset=utf-8",
	".json": "application/json",
}

// handleProofFile serves one file from an order's proof directory. Range
// requests are honoured so proof videos can seek. The file is opened through
// an os.Root on the proof directory, so neither ".." nor a symlink can reach
// anything outside it.
func (s *Server) handleProofFile(w http.ResponseWriter, r *http.Request) {
	order := r.PathValue("order")
	file := r.PathValue("file")
	if file == "" || file == "." || file == ".." || file != filepath.Base(file) {
		http.Error(w, "invalid proof file name", http.StatusBadRequest)
		return
	}
	contentType, ok := proofContentTypes[strings.ToLower(filepath.Ext(file))]
	if !ok {
		http.Error(w, "unsupported proof file type", http.StatusBadRequest)
		return
	}
	if !s.knownOrder(order) {
		http.Error(w, "order not found", http.StatusNotFound)
		return
	}
	// RuntimeDir is the layout's state directory, the only field ProofState
	// reads.
	dir, err := paths.Layout{State: s.runtimeDir}.ProofState(order)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "proof file not found", http.StatusNotFound)
			return
		}
		http.Error(w, "open proof directory failed", http.StatusInternalServerError)
		return
	}
	defer root.Close()

	f, err := root.Open(file)
	if err != nil {
		// Missing files and paths escaping the root both read as not found.
		http.Error(w, "proof file not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, "proof file not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, file, info.ModTime(), f)
}

// orderDelivery returns the canonical delivery state of order, when it has a
// branch of its own to review.
func (s *Server) orderDelivery(order string) (state.OrderDeliveryNode, bool) {
	if s.provider == nil || order == "" {
		return state.OrderDeliveryNode{}, false
	}
	for _, o := range s.provider.State().Projection.Orders {
		if o.ID == order {
			if o.Delivery == nil || o.Delivery.Branch == "" {
				return state.OrderDeliveryNode{}, false
			}
			return *o.Delivery, true
		}
	}
	return state.OrderDeliveryNode{}, false
}

// knownOrder reports whether order is in canonical state, read the same way
// handleSnapshot reads it.
func (s *Server) knownOrder(order string) bool {
	if s.provider == nil || order == "" {
		return false
	}
	for _, o := range s.provider.State().Projection.Orders {
		if o.ID == order {
			return true
		}
	}
	return false
}
