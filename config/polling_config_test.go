package config

import (
	"testing"
	"time"
)

func TestPollingIntervalDefaults(t *testing.T) {
	if got := DefaultConfig().Polling.Interval; got != 30*time.Second {
		t.Fatalf("DefaultConfig().Polling.Interval = %v, want 30s", got)
	}
	cfg, diagnostics, err := parseWithDiagnostics([]byte("mode = \"auto\"\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Polling.Interval != 30*time.Second || cfg.Polling.RawInterval != "30s" {
		t.Fatalf("Polling without [polling] = %#v, want 30s", cfg.Polling)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %#v", diagnostics)
	}
}

func TestPollingIntervalParsed(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		want       time.Duration
		normalized bool
	}{
		{name: "explicit", raw: "1m", want: time.Minute},
		{name: "minimum kept", raw: "5s", want: 5 * time.Second},
		{name: "under minimum raised", raw: "1s", want: 5 * time.Second, normalized: true},
		{name: "unparsable", raw: "soon", want: 30 * time.Second, normalized: true},
		{name: "zero", raw: "0s", want: 30 * time.Second, normalized: true},
		{name: "negative", raw: "-10s", want: 30 * time.Second, normalized: true},
		{name: "blank", raw: " ", want: 30 * time.Second, normalized: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, diagnostics, err := parseWithDiagnostics([]byte("[polling]\ninterval = \"" + tt.raw + "\"\n"))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if cfg.Polling.Interval != tt.want || cfg.Polling.RawInterval != tt.want.String() {
				t.Fatalf("Polling = %#v, want %v", cfg.Polling, tt.want)
			}
			found := false
			for _, d := range diagnostics {
				if d.FieldPath == "polling.interval" && d.Code == DiagnosticCodeConfigValueNormalized {
					found = true
				}
			}
			if found != tt.normalized {
				t.Fatalf("normalized diagnostic = %v, want %v (all: %#v)", found, tt.normalized, diagnostics)
			}
		})
	}
}
