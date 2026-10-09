package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/metrics"
)

type fakeMetrics struct {
	report metrics.Report
	err    error
}

func (f fakeMetrics) Report(context.Context) (metrics.Report, error) { return f.report, f.err }

// TestMetricsAreServed answers the dashboard's trust metrics as JSON, a
// failure as a 500 naming it, and no metrics source as not found.
func TestMetricsAreServed(t *testing.T) {
	layout := paths.New(t.TempDir())
	newServer := func(source MetricsSource) *Server {
		s, err := New(Options{RuntimeDir: layout.State, Metrics: source})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	s := newServer(fakeMetrics{report: metrics.Report{Head: "abc123", Months: []string{"2026-11"}}})
	resp, body := serveProof(t, s, "/api/metrics", nil)
	var got metrics.Report
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || got.Head != "abc123" {
		t.Fatalf("metrics = %d %s", resp.StatusCode, body)
	}

	s = newServer(fakeMetrics{err: errors.New("read canonical state: permission denied")})
	if resp, body := serveProof(t, s, "/api/metrics", nil); resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "permission denied") {
		t.Fatalf("failing metrics = %d %s, want 500", resp.StatusCode, body)
	}

	s = newServer(nil)
	if resp, _ := serveProof(t, s, "/api/metrics", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("no metrics source = %d, want 404", resp.StatusCode)
	}
}
