package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/failure"
)

func TestReportConfigDiagnosticsWarnsForReadOnlyCommands(t *testing.T) {
	validation := config.ValidationResult{
		Diagnostics: []config.ConfigDiagnostic{
			{
				FieldPath: "agents.claude.path",
				Message:   "directory not found",
				Severity:  config.DiagnosticSeverityFatal,
				Fix:       "Set agents.claude.path in .polaris.toml.",
			},
		},
	}

	var stderr bytes.Buffer
	if err := reportConfigDiagnostics(&stderr, "status", validation); err != nil {
		t.Fatalf("report diagnostics returned error for read-only command: %v", err)
	}

	output := stderr.String()
	if !strings.Contains(output, "config fatal: agents.claude.path: directory not found") {
		t.Fatalf("unexpected diagnostic output: %q", output)
	}
	if !strings.Contains(output, "Fix: Set agents.claude.path in .polaris.toml.") {
		t.Fatalf("expected fix instructions in output: %q", output)
	}
}

func TestReportConfigDiagnosticsFailsStartOnFatal(t *testing.T) {
	validation := config.ValidationResult{
		Diagnostics: []config.ConfigDiagnostic{
			{
				FieldPath: "agents.claude.path",
				Message:   "directory not found",
				Severity:  config.DiagnosticSeverityFatal,
				Fix:       "Set agents.claude.path in .polaris.toml.",
			},
		},
	}

	var stderr bytes.Buffer
	err := reportConfigDiagnostics(&stderr, "start", validation)
	if err == nil {
		t.Fatal("expected fatal diagnostics to block start")
	}
	if !strings.Contains(err.Error(), "fatal config diagnostics prevent start") {
		t.Fatalf("unexpected error: %v", err)
	}
	envelope := requireStartFailureEnvelope(t, err)
	if envelope.Outcome != StartBoundaryOutcomeAbort {
		t.Fatalf("outcome = %q, want %q", envelope.Outcome, StartBoundaryOutcomeAbort)
	}
	if envelope.Class != failure.FailureClassBackendInvariant {
		t.Fatalf("class = %q, want %q", envelope.Class, failure.FailureClassBackendInvariant)
	}
	if envelope.Recoverability != failure.FailureRecoverabilityHard {
		t.Fatalf("recoverability = %q, want %q", envelope.Recoverability, failure.FailureRecoverabilityHard)
	}
	assertFailureStateMessage(t, envelope.Message)
}

func TestReportConfigDiagnosticsStartsOnWarnings(t *testing.T) {
	validation := config.ValidationResult{
		Diagnostics: []config.ConfigDiagnostic{
			{
				FieldPath: "adapters",
				Message:   "adapters config was removed; the backlog is .polaris/todos.md or [tracker.linear]",
				Severity:  config.DiagnosticSeverityWarning,
				Code:      config.DiagnosticCodeConfigFieldRemoved,
			},
		},
	}

	var stderr bytes.Buffer
	if err := reportConfigDiagnostics(&stderr, "start", validation); err != nil {
		t.Fatalf("warnings should not block start: %v", err)
	}
	if !strings.Contains(stderr.String(), "config warning: adapters: adapters config was removed") {
		t.Fatalf("expected removed-field warning in output: %q", stderr.String())
	}
}

func requireStartFailureEnvelope(t *testing.T, err error) StartFailureEnvelope {
	t.Helper()

	var envelope StartFailureEnvelope
	if !errors.As(err, &envelope) {
		t.Fatalf("error = %T (%v), want StartFailureEnvelope", err, err)
	}
	return envelope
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
