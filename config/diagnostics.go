package config

import (
	"fmt"
	"os"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/stringx"
)

var statPath = os.Stat

// Validate classifies fatal and warning runtime diagnostics.
func Validate(config Config) ValidationResult {
	result := ValidationResult{
		Diagnostics: make([]ConfigDiagnostic, 0),
	}

	if config.Routing.Defaults.Provider == "" || config.Routing.Defaults.Model == "" {
		result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
			FieldPath: "routing.defaults",
			Message:   "routing defaults missing provider or model",
			Severity:  DiagnosticSeverityFatal,
			Fix:       "Set routing.defaults.provider and routing.defaults.model in .polaris/config.toml.",
			Code:      DiagnosticCodeRoutingDefaultsMissing,
		})
	} else if !isKnownProvider(config.Routing.Defaults.Provider) {
		result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
			FieldPath: "routing.defaults.provider",
			Message:   fmt.Sprintf("unknown provider %q (valid: claude, codex)", config.Routing.Defaults.Provider),
			Severity:  DiagnosticSeverityFatal,
			Fix:       "Set routing.defaults.provider to \"claude\" or \"codex\" in .polaris/config.toml.",
			Code:      DiagnosticCodeProviderUnknown,
		})
	}

	if rd := stringx.Normalize(config.Runtime.Default); rd != "" {
		switch rd {
		case "process", "cursor":
			// Known runtimes — ok.
		case "sprites":
			// The loop only rejects a sprites delivery order when its stage
			// completes, after the session has already run.
			result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
				FieldPath: "runtime.default",
				Message:   "the sprites runtime does not support delivery orders: their stages fail when the session completes",
				Severity:  DiagnosticSeverityWarning,
				Fix:       "Set runtime.default to \"process\" in .polaris/config.toml; delivery orders need the process runtime.",
				Code:      DiagnosticCodeRuntimeDeliveryUnsupported,
			})
		default:
			result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
				FieldPath: "runtime.default",
				Message:   fmt.Sprintf("unknown runtime %q (valid: process, sprites, cursor)", config.Runtime.Default),
				Severity:  DiagnosticSeverityWarning,
				Fix:       "Set runtime.default to \"process\", \"sprites\", or \"cursor\" in .polaris/config.toml.",
				Code:      DiagnosticCodeRuntimeDefaultUnknown,
			})
		}
	}

	if linear := config.Tracker.Linear; linear.Team != "" && linear.Project != "" {
		result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
			FieldPath: "tracker.linear",
			Message:   fmt.Sprintf("both team %q and project %q are set", linear.Team, linear.Project),
			Severity:  DiagnosticSeverityFatal,
			Fix:       "Set only one of tracker.linear.team and tracker.linear.project in .polaris/config.toml.",
			Code:      DiagnosticCodeLinearTargetConflict,
		})
	}

	// No PATH check needed for process runtime — it uses direct child processes.

	appendAgentDirDiagnostic := func(fieldPath, value string) {
		if value == "" {
			return
		}
		resolvedPath := filex.ExpandHome(value)
		info, err := statPath(resolvedPath)
		if err == nil && info.IsDir() {
			return
		}
		result.Diagnostics = append(result.Diagnostics, ConfigDiagnostic{
			FieldPath: fieldPath,
			Message:   fmt.Sprintf("directory %q not found", value),
			Severity:  DiagnosticSeverityFatal,
			Fix:       fmt.Sprintf("Create %s or update %s to the correct directory.", value, fieldPath),
			Code:      DiagnosticCodeAgentDirMissing,
			Meta: map[string]string{
				"path": value,
			},
		})
	}
	appendAgentDirDiagnostic("agents.claude.path", config.Agents.Claude.Path)
	appendAgentDirDiagnostic("agents.codex.path", config.Agents.Codex.Path)

	return result
}

func isKnownProvider(provider string) bool {
	switch stringx.Normalize(provider) {
	case "claude", "codex":
		return true
	}
	return false
}
