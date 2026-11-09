package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/tracker"
)

const (
	defaultRoutingProvider = "claude"
	defaultRoutingModel    = "claude-opus-5-5"
	defaultMode            = string(state.RunModeSupervised)
	defaultMaxConcurrency  = 3
	defaultRuntimeName     = "process"
	defaultServerPort      = 3000

	defaultGitHubDraftPROnStart = true
	defaultGitHubRemote         = "origin"
	defaultGitHubBase           = "main"

	defaultIOSGoldenSimulator = "Golden"
	// defaultIOSSimulators is the measured safe number of simulators on a
	// 32 GB Mac (brain: codebase/ios-simulator-capacity).
	defaultIOSSimulators = 2

	defaultLinearLabel         = "polaris"
	defaultLinearEligibleState = "Todo"
	defaultLinearAPIKeyEnv     = "LINEAR_API_KEY"
)

// Load reads and validates config from disk.
func Load(path string) (Config, ValidationResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			config := DefaultConfig()
			return config, Validate(config), nil
		}
		return Config{}, ValidationResult{}, fmt.Errorf("read %s: %w", path, err)
	}

	config, parseDiagnostics, err := parseWithDiagnostics(data)
	if err != nil {
		return Config{}, ValidationResult{}, err
	}
	validation := Validate(config)
	validation.Diagnostics = append(parseDiagnostics, validation.Diagnostics...)
	return config, validation, nil
}

// Parse parses a .polaris/config.toml payload and applies omitted-field defaults.
func Parse(data []byte) (Config, error) {
	config, _, err := parseWithDiagnostics(data)
	return config, err
}

func parseWithDiagnostics(data []byte) (Config, []ConfigDiagnostic, error) {
	var config Config
	metadata, err := toml.Decode(string(data), &config)
	if err != nil {
		return Config{}, nil, fmt.Errorf("parse .polaris/config.toml: %w", err)
	}

	diagnostics := make([]ConfigDiagnostic, 0)
	applyDefaultsFromMetadata(&config, metadata, &diagnostics)
	appendUndecodedDiagnostics(metadata, &diagnostics)
	normalizeParsedValues(&config, metadata, &diagnostics)
	if problem := normalizeIOSProof(config.Proof.IOS, metadata, &diagnostics); problem != "" {
		// A section that cannot drive xcodebuild is dropped with a warning,
		// so the project still starts and the pilot skill reports it unconfigured.
		diagnostics = append(diagnostics, ConfigDiagnostic{
			FieldPath: "proof.ios",
			Message:   problem + "; [proof.ios] ignored",
			Severity:  DiagnosticSeverityWarning,
			Fix:       "Set exactly one of proof.ios.workspace and proof.ios.project, and proof.ios.scheme, in .polaris/config.toml.",
			Code:      DiagnosticCodeProofIOSInvalid,
		})
		config.Proof.IOS = nil
	}
	normalizeFeatureMap(&config.Proof.FeatureMap, &diagnostics)
	return config, diagnostics, nil
}

// normalizeFeatureMap trims [proof] feature_map and drops, with a warning,
// a path that is absolute or leaves the project.
func normalizeFeatureMap(path *string, diagnostics *[]ConfigDiagnostic) {
	*path = strings.TrimSpace(*path)
	if *path == "" {
		return
	}
	clean := filepath.Clean(filepath.FromSlash(*path))
	if !filepath.IsAbs(clean) && filepath.IsLocal(clean) {
		*path = filepath.ToSlash(clean)
		return
	}
	*diagnostics = append(*diagnostics, ConfigDiagnostic{
		FieldPath: "proof.feature_map",
		Message:   fmt.Sprintf("proof.feature_map %q is not a path inside the project; ignored", *path),
		Severity:  DiagnosticSeverityWarning,
		Fix:       "Set proof.feature_map to the screens.json path relative to the project root, such as \"Demos/ScreenMap/screens.json\".",
		Code:      DiagnosticCodeProofFeatureMapInvalid,
	})
	*path = ""
}

// normalizeIOSProof trims and validates [proof.ios] when it is present. It
// returns why the section is unusable, or "" when it is absent or valid.
func normalizeIOSProof(ios *IOSProofConfig, metadata toml.MetaData, diagnostics *[]ConfigDiagnostic) string {
	if ios == nil {
		return ""
	}
	ios.Workspace = strings.TrimSpace(ios.Workspace)
	ios.Project = strings.TrimSpace(ios.Project)
	ios.Scheme = strings.TrimSpace(ios.Scheme)
	ios.BundleID = strings.TrimSpace(ios.BundleID)
	if metadata.IsDefined("proof", "ios", "golden_simulator") {
		normalizeRequiredString(diagnostics, "proof.ios.golden_simulator", &ios.GoldenSimulator, defaultIOSGoldenSimulator)
	} else {
		ios.GoldenSimulator = defaultIOSGoldenSimulator
	}
	switch signing := stringx.Normalize(ios.Signing); signing {
	case IOSSigningAdhoc, IOSSigningNone:
		ios.Signing = signing
	case "":
		if metadata.IsDefined("proof", "ios", "signing") {
			appendNormalizedValueDiagnostic(diagnostics, "proof.ios.signing",
				fmt.Sprintf("proof.ios.signing is empty; using %q", IOSSigningAdhoc),
			)
		}
		ios.Signing = IOSSigningAdhoc
	default:
		appendNormalizedValueDiagnostic(diagnostics, "proof.ios.signing",
			fmt.Sprintf("proof.ios.signing %q unsupported; using %q", ios.Signing, IOSSigningAdhoc),
		)
		ios.Signing = IOSSigningAdhoc
	}
	if !metadata.IsDefined("proof", "ios", "simulators") {
		ios.Simulators = defaultIOSSimulators
	} else if ios.Simulators < 1 {
		appendNormalizedValueDiagnostic(diagnostics, "proof.ios.simulators",
			fmt.Sprintf("proof.ios.simulators %d is below 1; using %d", ios.Simulators, defaultIOSSimulators),
		)
		ios.Simulators = defaultIOSSimulators
	}

	switch {
	case strings.HasPrefix(ios.GoldenSimulator, state.SimClonePrefix):
		// Polaris deletes every simulator so named that holds no lease.
		return fmt.Sprintf("golden_simulator %q starts with %s, the prefix of Polaris's clones", ios.GoldenSimulator, state.SimClonePrefix)
	case ios.Workspace == "" && ios.Project == "":
		return "set workspace or project"
	case ios.Workspace != "" && ios.Project != "":
		return "set only one of workspace and project"
	case ios.Scheme == "":
		return "scheme is required"
	}
	return ""
}

func applyDefaultsFromMetadata(config *Config, metadata toml.MetaData, diagnostics *[]ConfigDiagnostic) {
	if !metadata.IsDefined("skills", "paths") || len(config.Skills.Paths) == 0 {
		if metadata.IsDefined("skills", "paths") && len(config.Skills.Paths) == 0 {
			appendNormalizedValueDiagnostic(diagnostics,
				"skills.paths",
				"skills.paths is empty; using default skill paths",
			)
		}
		config.Skills.Paths = defaultSkillPaths()
	}

	if !metadata.IsDefined("routing", "defaults", "provider") {
		config.Routing.Defaults.Provider = defaultRoutingProvider
	}
	if !metadata.IsDefined("routing", "defaults", "model") {
		config.Routing.Defaults.Model = defaultRoutingModel
	}

	if !metadata.IsDefined("mode") {
		config.Mode = defaultMode
	}

	if !metadata.IsDefined("concurrency", "max_concurrency") {
		config.Concurrency.MaxConcurrency = defaultMaxConcurrency
	}

	config.Runtime.spritesDefined = metadata.IsDefined("runtime", "sprites")
	config.Runtime.cursorDefined = metadata.IsDefined("runtime", "cursor")
	if !metadata.IsDefined("runtime", "default") {
		config.Runtime.Default = defaultRuntimeName
	}
	if !metadata.IsDefined("runtime", "sprites", "max_concurrent") {
		config.Runtime.Sprites.MaxConcurrent = 50
	}
	if !metadata.IsDefined("runtime", "cursor", "max_concurrent") {
		config.Runtime.Cursor.MaxConcurrent = 10
	}

	if !metadata.IsDefined("server", "port") {
		config.Server.Port = defaultServerPort
	}

	if !metadata.IsDefined("github", "draft_pr_on_start") {
		config.GitHub.DraftPROnStart = defaultGitHubDraftPROnStart
	}
	if !metadata.IsDefined("github", "remote") {
		config.GitHub.Remote = defaultGitHubRemote
	}
	if !metadata.IsDefined("github", "base") {
		config.GitHub.Base = defaultGitHubBase
	}

	if !metadata.IsDefined("tracker", "linear", "label") {
		config.Tracker.Linear.Label = defaultLinearLabel
	}
	if !metadata.IsDefined("tracker", "linear", "eligible_states") {
		config.Tracker.Linear.EligibleStates = []string{defaultLinearEligibleState}
	}
	if !metadata.IsDefined("tracker", "linear", "api_key_env") {
		config.Tracker.Linear.APIKeyEnv = defaultLinearAPIKeyEnv
	}

	if !metadata.IsDefined("polling", "interval") {
		config.Polling = defaultPollingConfig()
	}

	if !metadata.IsDefined("enforce", "ratchet") {
		config.Enforce.Ratchet = DefaultRatchetPatterns()
	}
	if !metadata.IsDefined("enforce", "source_extensions") {
		config.Enforce.SourceExtensions = DefaultSourceExtensions()
	}
}

func appendUndecodedDiagnostics(metadata toml.MetaData, diagnostics *[]ConfigDiagnostic) {
	for _, key := range metadata.Undecoded() {
		fieldPath := keyPath(key)
		if fieldPath == "" {
			continue
		}

		if message, ok := removedFieldWarning(fieldPath); ok {
			*diagnostics = append(*diagnostics, ConfigDiagnostic{
				FieldPath: fieldPath,
				Message:   message,
				Severity:  DiagnosticSeverityWarning,
				Code:      DiagnosticCodeConfigFieldRemoved,
			})
			continue
		}

		*diagnostics = append(*diagnostics, ConfigDiagnostic{
			FieldPath: fieldPath,
			Message:   fmt.Sprintf("unknown config field %q ignored", fieldPath),
			Severity:  DiagnosticSeverityWarning,
			Code:      DiagnosticCodeConfigFieldUnknown,
		})
	}
}

func keyPath(key toml.Key) string {
	if len(key) == 0 {
		return ""
	}
	parts := make([]string, 0, len(key))
	for _, raw := range key {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		parts = append(parts, trimmed)
	}
	return strings.Join(parts, ".")
}

func removedFieldWarning(fieldPath string) (string, bool) {
	switch {
	case hasFieldPrefix(fieldPath, "adapters"):
		return "adapters config was removed; the backlog is .polaris/todos.md or [tracker.linear]", true
	case hasFieldPrefix(fieldPath, "recovery"):
		return "recovery config was removed; field ignored and defaults applied", true
	case hasFieldPrefix(fieldPath, "monitor"):
		return "monitor config was removed; field ignored and defaults applied", true
	case hasFieldPrefix(fieldPath, "routing.tags"):
		return "routing.tags was removed; scheduler controls per-stage routing", true
	case hasFieldPrefix(fieldPath, "concurrency.max_cooks"):
		return "concurrency.max_cooks was removed; use concurrency.max_concurrency", true
	case hasFieldPrefix(fieldPath, "concurrency.max_completion_overflow"):
		return "concurrency.max_completion_overflow was removed; runtime uses a fixed internal default", true
	case hasFieldPrefix(fieldPath, "concurrency.merge_backpressure_threshold"):
		return "concurrency.merge_backpressure_threshold was removed; runtime uses a fixed internal default", true
	case hasFieldPrefix(fieldPath, "concurrency.shutdown_timeout"):
		return "concurrency.shutdown_timeout was removed; shutdown uses a fixed 2s deadline", true
	case hasFieldPrefix(fieldPath, "runtime.process"):
		return "runtime.process.max_concurrent was removed; concurrency.max_concurrency tickets, each a driver and its agents, bound local sessions", true
	default:
		return "", false
	}
}

func hasFieldPrefix(fieldPath, prefix string) bool {
	return fieldPath == prefix || strings.HasPrefix(fieldPath, prefix+".")
}

func appendNormalizedValueDiagnostic(diagnostics *[]ConfigDiagnostic, fieldPath, message string) {
	*diagnostics = append(*diagnostics, ConfigDiagnostic{
		FieldPath: fieldPath,
		Message:   message,
		Severity:  DiagnosticSeverityWarning,
		Code:      DiagnosticCodeConfigValueNormalized,
	})
}

func normalizeParsedValues(config *Config, metadata toml.MetaData, diagnostics *[]ConfigDiagnostic) {
	mode := stringx.Normalize(config.Mode)
	switch mode {
	case "":
		config.Mode = defaultMode
	case string(state.RunModeAuto), string(state.RunModeSupervised), string(state.RunModeManual):
		config.Mode = mode
	default:
		appendNormalizedValueDiagnostic(diagnostics, "mode",
			fmt.Sprintf("mode %q unsupported; using %q", config.Mode, defaultMode),
		)
		config.Mode = defaultMode
	}

	provider := stringx.Normalize(config.Routing.Defaults.Provider)
	switch provider {
	case "":
		if metadata.IsDefined("routing", "defaults", "provider") {
			appendNormalizedValueDiagnostic(diagnostics, "routing.defaults.provider",
				fmt.Sprintf("provider not set; using %q", defaultRoutingProvider),
			)
		}
		config.Routing.Defaults.Provider = defaultRoutingProvider
	case "claude", "codex":
		config.Routing.Defaults.Provider = provider
	default:
		appendNormalizedValueDiagnostic(diagnostics, "routing.defaults.provider",
			fmt.Sprintf("provider %q unsupported; using %q", config.Routing.Defaults.Provider, defaultRoutingProvider),
		)
		config.Routing.Defaults.Provider = defaultRoutingProvider
	}

	if strings.TrimSpace(config.Routing.Defaults.Model) == "" {
		if metadata.IsDefined("routing", "defaults", "model") {
			appendNormalizedValueDiagnostic(diagnostics, "routing.defaults.model",
				fmt.Sprintf("model not set; using %q", defaultRoutingModel),
			)
		}
		config.Routing.Defaults.Model = defaultRoutingModel
	}

	if config.Concurrency.MaxConcurrency <= 0 {
		if metadata.IsDefined("concurrency", "max_concurrency") {
			appendNormalizedValueDiagnostic(diagnostics, "concurrency.max_concurrency",
				fmt.Sprintf("max_concurrency=%d is invalid; using %d", config.Concurrency.MaxConcurrency, defaultMaxConcurrency),
			)
		}
		config.Concurrency.MaxConcurrency = defaultMaxConcurrency
	}

	if strings.TrimSpace(config.Runtime.Default) == "" {
		config.Runtime.Default = defaultRuntimeName
	} else {
		config.Runtime.Default = stringx.Normalize(config.Runtime.Default)
		switch config.Runtime.Default {
		case "process", "sprites", "cursor":
		default:
			appendNormalizedValueDiagnostic(diagnostics, "runtime.default",
				fmt.Sprintf("runtime.default %q unsupported; using %q", config.Runtime.Default, defaultRuntimeName),
			)
			config.Runtime.Default = defaultRuntimeName
		}
	}

	normalizeRuntimeMaxConcurrent(
		"runtime.sprites.max_concurrent",
		metadata.IsDefined("runtime", "sprites", "max_concurrent"),
		&config.Runtime.Sprites.MaxConcurrent,
		50,
		diagnostics,
	)
	normalizeRuntimeMaxConcurrent(
		"runtime.cursor.max_concurrent",
		metadata.IsDefined("runtime", "cursor", "max_concurrent"),
		&config.Runtime.Cursor.MaxConcurrent,
		10,
		diagnostics,
	)

	if config.Server.Port < 0 || config.Server.Port > 65535 {
		appendNormalizedValueDiagnostic(diagnostics, "server.port",
			fmt.Sprintf("server.port=%d is invalid; using %d", config.Server.Port, defaultServerPort),
		)
		config.Server.Port = defaultServerPort
	}

	normalizeRequiredString(diagnostics, "github.remote", &config.GitHub.Remote, defaultGitHubRemote)
	normalizeRequiredString(diagnostics, "github.base", &config.GitHub.Base, defaultGitHubBase)

	normalizeLinear(&config.Tracker.Linear, diagnostics)
	normalizePolling(&config.Polling, diagnostics)
	normalizeEnforce(&config.Enforce, diagnostics)
	normalizeAgentRoles(&config.Agents, diagnostics)
}

// normalizePolling parses [polling] interval. An unparsable or non-positive
// interval falls back to the default, and one under MinPollingInterval is
// raised to it, each with a diagnostic.
func normalizePolling(polling *PollingConfig, diagnostics *[]ConfigDiagnostic) {
	raw := strings.TrimSpace(polling.RawInterval)
	interval, err := time.ParseDuration(raw)
	switch {
	case err != nil || interval <= 0:
		appendNormalizedValueDiagnostic(diagnostics, "polling.interval",
			fmt.Sprintf("polling.interval %q is not a positive duration; using %q", polling.RawInterval, DefaultPollingInterval),
		)
		interval = DefaultPollingInterval
	case interval < MinPollingInterval:
		appendNormalizedValueDiagnostic(diagnostics, "polling.interval",
			fmt.Sprintf("polling.interval %q is under the %s minimum; using %q", polling.RawInterval, MinPollingInterval, MinPollingInterval),
		)
		interval = MinPollingInterval
	}
	polling.RawInterval = interval.String()
	polling.Interval = interval
}

// normalizeLinear trims [tracker.linear], falls back to defaults for blank
// values, and drops states keys that are not normalized states.
func normalizeLinear(linear *LinearConfig, diagnostics *[]ConfigDiagnostic) {
	linear.Team = strings.TrimSpace(linear.Team)
	linear.Project = strings.TrimSpace(linear.Project)
	normalizeRequiredString(diagnostics, "tracker.linear.label", &linear.Label, defaultLinearLabel)
	normalizeRequiredString(diagnostics, "tracker.linear.api_key_env", &linear.APIKeyEnv, defaultLinearAPIKeyEnv)

	eligible := make([]string, 0, len(linear.EligibleStates))
	for _, name := range linear.EligibleStates {
		if name = strings.TrimSpace(name); name != "" {
			eligible = append(eligible, name)
		}
	}
	if len(eligible) == 0 {
		appendNormalizedValueDiagnostic(diagnostics, "tracker.linear.eligible_states",
			fmt.Sprintf("tracker.linear.eligible_states is empty; using [%q]", defaultLinearEligibleState),
		)
		eligible = []string{defaultLinearEligibleState}
	}
	linear.EligibleStates = eligible

	if len(linear.States) == 0 {
		linear.States = nil
		return
	}
	states := make(map[string]string, len(linear.States))
	// claimedBy maps a lowercased Linear name to the key that claimed it.
	// Keys are visited sorted, so the same entry wins on every load.
	claimedBy := make(map[string]string, len(linear.States))
	for _, key := range slices.Sorted(maps.Keys(linear.States)) {
		normalized := stringx.Normalize(key)
		name := strings.TrimSpace(linear.States[key])
		if first, taken := claimedBy[strings.ToLower(name)]; taken && name != "" {
			*diagnostics = append(*diagnostics, ConfigDiagnostic{
				FieldPath: "tracker.linear.states." + key,
				Message:   fmt.Sprintf("tracker.linear.states.%s = %q duplicates tracker.linear.states.%s; entry ignored", key, name, first),
				Severity:  DiagnosticSeverityWarning,
				Fix:       "Map each Linear state name from one tracker.linear.states key only.",
				Code:      DiagnosticCodeLinearStateUnknown,
			})
			continue
		}
		state := tracker.IssueState(normalized)
		if !state.Valid() || state == tracker.IssueBlocked || state == tracker.IssueOther || name == "" {
			*diagnostics = append(*diagnostics, ConfigDiagnostic{
				FieldPath: "tracker.linear.states." + key,
				Message:   fmt.Sprintf("tracker.linear.states.%s = %q unusable; entry ignored", key, name),
				Severity:  DiagnosticSeverityWarning,
				Fix:       "Key tracker.linear.states by todo, in_progress, in_review, merging, rework, done or cancelled, with a non-empty Linear state name.",
				Code:      DiagnosticCodeLinearStateUnknown,
			})
			continue
		}
		states[normalized] = name
		claimedBy[strings.ToLower(name)] = key
	}
	if len(states) == 0 {
		states = nil
	}
	linear.States = states
}

// normalizeRequiredString trims value and falls back to fallback when it is
// blank. Omitted fields are already defaulted, so a blank value here was set
// explicitly and earns a diagnostic.
func normalizeRequiredString(diagnostics *[]ConfigDiagnostic, fieldPath string, value *string, fallback string) {
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		appendNormalizedValueDiagnostic(diagnostics, fieldPath,
			fmt.Sprintf("%s is empty; using %q", fieldPath, fallback),
		)
		trimmed = fallback
	}
	*value = trimmed
}

func normalizeRuntimeMaxConcurrent(
	fieldPath string,
	isDefined bool,
	value *int,
	fallback int,
	diagnostics *[]ConfigDiagnostic,
) {
	if value == nil || *value >= 0 {
		return
	}
	if isDefined {
		appendNormalizedValueDiagnostic(diagnostics, fieldPath,
			fmt.Sprintf("%s=%d is invalid; using %d", fieldPath, *value, fallback),
		)
	}
	*value = fallback
}
