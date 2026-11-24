package config

import (
	"strings"
	"testing"
)

// TestAgentRolesOverrideTheBuiltInModels reads [agents.roles.<role>]: a
// configured model and effort win over the built-in role model, a role
// with no table keeps the built-in one, and an unknown effort is dropped
// with a warning.
func TestAgentRolesOverrideTheBuiltInModels(t *testing.T) {
	cfg, diagnostics, err := parseWithDiagnostics([]byte(`
[agents.roles.gatherer]
model = " claude-opus-5-5 "
effort = "HIGH"

[agents.roles.student]
effort = "extreme"
`))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		role, model, effort string
	}{
		{"gatherer", "claude-opus-5-5", "high"},
		{"gatherer-free", "", ""},
		// An unknown effort falls back to the built-in one.
		{"student", "claude-haiku-5-5", "low"},
		{"scribe", "claude-haiku-5-5", "low"},
		{"chronicler", "claude-haiku-5-5", "low"},
		{"tester", "claude-sonnet-5-5", "low"},
		{"pilot", "claude-sonnet-5-5", "medium"},
		{"profiler", "claude-sonnet-5-5", "medium"},
		{"driver", "claude-opus-5-5", "medium"},
		{"teacher", "claude-opus-5-5", "medium"},
		{"reviewer", "claude-opus-5-5", "medium"},
		{"auditor", "claude-opus-5-5", "medium"},
		{"mystic", "", ""},
	}
	for _, tt := range tests {
		model, effort := cfg.Agents.RoleDefaults(tt.role)
		if model != tt.model || effort != tt.effort {
			t.Errorf("RoleDefaults(%q) = %q, %q; want %q, %q", tt.role, model, effort, tt.model, tt.effort)
		}
	}
	found := false
	for _, d := range diagnostics {
		if d.FieldPath == "agents.roles.student.effort" && strings.Contains(d.Message, `"extreme"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v, want a warning for student's effort", diagnostics)
	}
}
