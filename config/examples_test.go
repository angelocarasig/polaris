package config

import (
	"path/filepath"
	"testing"
)

// TestExampleConfigsParse loads every examples/*/.polaris/config.toml and
// fails on any diagnostic, so the examples never document a removed,
// unknown or invalid field.
func TestExampleConfigsParse(t *testing.T) {
	configs, err := filepath.Glob(filepath.Join("..", "examples", "*", ".polaris", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) < 3 {
		t.Fatalf("found %d example configs (%v), want at least 3", len(configs), configs)
	}
	for _, path := range configs {
		example := filepath.Base(filepath.Dir(filepath.Dir(path)))
		t.Run(example, func(t *testing.T) {
			cfg, validation, err := Load(path)
			if err != nil {
				t.Fatalf("Load(%s): %v", path, err)
			}
			for _, d := range validation.Diagnostics {
				t.Errorf("%s: %s diagnostic %s at %s: %s", path, d.Severity, d.Code, d.FieldPath, d.Message)
			}
			if example == "ios-linear" {
				if !cfg.Tracker.Linear.Enabled() {
					t.Error("ios-linear: [tracker.linear] is not enabled")
				}
				if cfg.Proof.IOS == nil {
					t.Error("ios-linear: [proof.ios] was dropped")
				}
			}
		})
	}
}
