package server

import (
	"context"
	"net/http"

	"github.com/angelocarasig/polaris/metrics"
)

// MetricsSource computes the dashboard's trust metrics.
type MetricsSource interface {
	Report(ctx context.Context) (metrics.Report, error)
}

// handleMetrics answers the trust metrics, computed on request: what can
// be measured, with a warning for each source that could not be read.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metrics == nil {
		http.Error(w, "trust metrics not configured", http.StatusNotFound)
		return
	}
	report, err := s.metrics.Report(r.Context())
	if err != nil {
		http.Error(w, "trust metrics failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
