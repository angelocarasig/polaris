package config

import (
	"strings"
	"testing"
)

func TestProofFeatureMap(t *testing.T) {
	if got := DefaultConfig().Proof.FeatureMap; got != "" {
		t.Fatalf("default feature_map = %q, want empty (search the tracked *screens.json files)", got)
	}
	cfg, diagnostics, err := parseWithDiagnostics([]byte("[proof]\nfeature_map = \" Demos/ScreenMap/screens.json \"\n"))
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("parse: %v, %#v", err, diagnostics)
	}
	if cfg.Proof.FeatureMap != "Demos/ScreenMap/screens.json" {
		t.Fatalf("feature_map = %q, want the trimmed path", cfg.Proof.FeatureMap)
	}
}

// TestProofFeatureMapOutsideTheProject drops a path that is absolute or
// leaves the project, with a warning saying so.
func TestProofFeatureMapOutsideTheProject(t *testing.T) {
	for _, path := range []string{"/tmp/screens.json", "../other/screens.json", "Demos/../../screens.json"} {
		cfg, diagnostics, err := parseWithDiagnostics([]byte("[proof]\nfeature_map = \"" + path + "\"\n"))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Proof.FeatureMap != "" {
			t.Fatalf("%s: feature_map = %q, want it dropped", path, cfg.Proof.FeatureMap)
		}
		if len(diagnostics) != 1 || diagnostics[0].Code != DiagnosticCodeProofFeatureMapInvalid ||
			diagnostics[0].FieldPath != "proof.feature_map" || !strings.Contains(diagnostics[0].Message, "inside the project") {
			t.Fatalf("%s: diagnostics = %#v, want one proof_feature_map_invalid warning", path, diagnostics)
		}
	}
}
