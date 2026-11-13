package config

import (
	"os"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/paths"
)

const (
	// DefaultConfigPath is the project config path relative to the project root.
	DefaultConfigPath = paths.ConfigRel
)

// Config is the top-level .polaris/config.toml contract for runtime wiring.
type Config struct {
	Routing     RoutingConfig     `toml:"routing"`
	Skills      SkillsConfig      `toml:"skills"`
	Mode        string            `toml:"mode"`
	Concurrency ConcurrencyConfig `toml:"concurrency"`
	Agents      AgentsConfig      `toml:"agents"`
	Runtime     RuntimeConfig     `toml:"runtime"`
	Server      ServerConfig      `toml:"server"`
	GitHub      GitHubConfig      `toml:"github"`
	Proof       ProofConfig       `toml:"proof"`
	Tracker     TrackerConfig     `toml:"tracker"`
	Polling     PollingConfig     `toml:"polling"`
	Enforce     EnforceConfig     `toml:"enforce"`
}

// EnforceConfig is the [enforce] section: the checks Polaris runs inside
// every agent session through Claude Code hooks, and the quick-fix ratchet.
type EnforceConfig struct {
	// Format and Lint run after each Edit or Write, in that order, with
	// {files} replaced by the touched files. Empty skips the step.
	Format string `toml:"format"`
	Lint   string `toml:"lint"`
	// FormatGlob and LintGlob limit each command to the files they match,
	// by the ratchet's glob rules; empty means every file.
	FormatGlob string `toml:"format_glob"`
	LintGlob   string `toml:"lint_glob"`
	// Ratchet lists the patterns `polaris enforce ratchet` counts. Unset
	// means DefaultRatchetPatterns; an empty list counts nothing.
	Ratchet []RatchetPattern `toml:"ratchet"`
	// AllowMarkdown lets agents create new markdown files.
	AllowMarkdown bool `toml:"allow_markdown"`
	// SourceExtensions are the file extensions, such as ".swift", that only
	// source-writing roles (student, tester) may write. Unset means
	// DefaultSourceExtensions.
	SourceExtensions []string `toml:"source_extensions"`
}

// DefaultSourceExtensions are the source files only students and testers
// write when [enforce] sets no source_extensions.
func DefaultSourceExtensions() []string {
	return []string{
		".swift", ".m", ".mm", ".h", ".hpp", ".c", ".cc", ".cpp",
		".go", ".rs", ".kt", ".kts", ".java", ".scala", ".cs", ".dart",
		".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte",
		".py", ".rb", ".php", ".ipynb",
	}
}

// RatchetPattern is one quick fix the ratchet keeps from growing: a regular
// expression counted in every file Glob matches. A Glob without a slash
// matches the file name; one with a slash matches the repo-relative path,
// with ** for any number of directories.
type RatchetPattern struct {
	Name    string `toml:"name"`
	Pattern string `toml:"pattern"`
	Glob    string `toml:"glob"`
}

// DefaultRatchetPatterns are the Swift quick fixes counted when [enforce]
// sets no ratchet: delays and sleeps that paper over ordering, and errors
// thrown away by a try? whose result nothing reads.
func DefaultRatchetPatterns() []RatchetPattern {
	return []RatchetPattern{
		{Name: "asyncAfter", Pattern: `\.asyncAfter\(`, Glob: "*.swift"},
		{Name: "Task.sleep", Pattern: `Task\.sleep\(`, Glob: "*.swift"},
		{Name: "discarded try?", Pattern: `^\s*(_\s*=\s*)?try\?`, Glob: "*.swift"},
	}
}

// PollingConfig is the [polling] section: how often the loop reads tracker
// and GitHub state for its delivery orders.
type PollingConfig struct {
	// RawInterval is the interval as written, a time.ParseDuration string
	// such as "30s".
	RawInterval string `toml:"interval"`
	// Interval is RawInterval parsed, at least MinPollingInterval.
	Interval time.Duration `toml:"-"`
}

const (
	// DefaultPollingInterval is the [polling] interval when none is set.
	DefaultPollingInterval = 30 * time.Second
	// MinPollingInterval is the shortest [polling] interval; shorter values
	// are raised to it.
	MinPollingInterval = 5 * time.Second
)

// TrackerConfig selects the issue tracker. With no [tracker.linear] team or
// project, the backlog is the local .polaris/todos.md tracker.
type TrackerConfig struct {
	Linear LinearConfig `toml:"linear"`
}

// LinearConfig is the [tracker.linear] section. Linear is the active tracker
// only when Team or Project is set; setting both is a fatal diagnostic.
type LinearConfig struct {
	// Team is the team key, e.g. "ENG".
	Team string `toml:"team"`
	// Project is the project slug ID.
	Project string `toml:"project"`
	// Label opts an issue in to Polaris. Defaults to "polaris".
	Label string `toml:"label"`
	// EligibleStates are the Linear state names Polaris schedules from.
	// Defaults to ["Todo"].
	EligibleStates []string `toml:"eligible_states"`
	// States maps a normalized state (todo, in_progress, in_review, merging,
	// rework, done, cancelled) to this workspace's Linear state name.
	States map[string]string `toml:"states"`
	// APIKeyEnv names the environment variable holding the personal API key.
	// Defaults to LINEAR_API_KEY. Only `polaris start` reads it.
	APIKeyEnv string `toml:"api_key_env"`
}

// Enabled reports whether Linear is the active tracker.
func (c LinearConfig) Enabled() bool {
	return c.Team != "" || c.Project != ""
}

// ProofConfig configures proof stages. Flows always come from
// paths.Layout.ProofFlows, so they are not configurable here.
type ProofConfig struct {
	// IOS is the [proof.ios] section; nil when the project has no iOS proof.
	IOS *IOSProofConfig `toml:"ios"`
	// FeatureMap is the feature map's path (a screens.json file of screens
	// and the actions between them), relative to the project root. Empty
	// means the one tracked *screens.json file, if there is exactly one.
	FeatureMap string `toml:"feature_map"`
}

// IOSProofConfig is the [proof.ios] section read by the pilot and test skills
// through `polaris proof config --json`. Parsing validates it: exactly one of
// Workspace and Project is set, and Scheme is set. An invalid section becomes
// a proof_ios_invalid warning and is dropped (Proof.IOS is nil).
type IOSProofConfig struct {
	// Workspace is the .xcworkspace path, relative to the project root.
	Workspace string `toml:"workspace" json:"workspace"`
	// Project is the .xcodeproj path, relative to the project root.
	Project string `toml:"project" json:"project"`
	// Scheme is the shared Xcode scheme to build.
	Scheme string `toml:"scheme" json:"scheme"`
	// BundleID is the app's bundle identifier. When empty, the skill reads
	// PRODUCT_BUNDLE_IDENTIFIER from xcodebuild -showBuildSettings -json.
	BundleID string `toml:"bundle_id" json:"bundle_id"`
	// GoldenSimulator is the simulator each order clones. Polaris never
	// modifies it.
	GoldenSimulator string `toml:"golden_simulator" json:"golden_simulator"`
	// Signing is how the skills sign simulator builds: IOSSigningAdhoc
	// (the default) or IOSSigningNone.
	Signing string `toml:"signing" json:"signing"`
	// Simulators is how many clones of the golden simulator may exist at
	// once, across every order. Agents lease them through `polaris sim`.
	Simulators int `toml:"simulators" json:"simulators"`
}

// [proof.ios] signing values.
const (
	// IOSSigningAdhoc signs simulator builds ad hoc, so entitlements such as
	// App Groups are embedded and the app and its XCTest host can launch.
	IOSSigningAdhoc = "adhoc"
	// IOSSigningNone builds with CODE_SIGNING_ALLOWED=NO, for projects that
	// cannot be signed ad hoc.
	IOSSigningNone = "none"
)

// GitHubConfig controls how delivery orders reach GitHub through gh and git.
type GitHubConfig struct {
	// DraftPROnStart opens a draft PR after an order's first stage commit.
	DraftPROnStart bool `toml:"draft_pr_on_start"`
	// Remote is the git remote order branches are pushed to.
	Remote string `toml:"remote"`
	// Base is the branch PRs target.
	Base string `toml:"base"`
}

type RoutingConfig struct {
	Defaults ModelPolicy `toml:"defaults"`
}

type ModelPolicy struct {
	Provider string `toml:"provider"`
	Model    string `toml:"model"`
}

type SkillsConfig struct {
	Paths []string `toml:"paths"`
}

type ConcurrencyConfig struct {
	// MaxConcurrency is how many tickets (orders) run at once. An order's
	// role agents do not count toward it; reducer.MaxLiveAgents caps them
	// per order.
	MaxConcurrency int `toml:"max_concurrency"`
}

type ProviderConfig struct {
	Path string   `toml:"path"`
	Args []string `toml:"args"`
}

type AgentsConfig struct {
	Claude ProviderConfig `toml:"claude"`
	Codex  ProviderConfig `toml:"codex"`
	// Roles are [agents.roles.<role>]: the model and effort an order's
	// role agent runs on when its spawn names none. See RoleDefaults.
	Roles map[string]AgentRoleConfig `toml:"roles"`
}

// RuntimeConfig controls the default runtime for spawned cook sessions.
// The process runtime has no cap of its own: local sessions are bounded by
// concurrency.max_concurrency tickets, each a driver and its agents.
type RuntimeConfig struct {
	Default string        `toml:"default"` // runtime kind, defaults to process
	Sprites SpritesConfig `toml:"sprites"`
	Cursor  CursorConfig  `toml:"cursor"`

	spritesDefined bool
	cursorDefined  bool
}

type SpritesConfig struct {
	TokenEnv      string `toml:"token_env"`
	BaseURL       string `toml:"base_url"`
	SpriteName    string `toml:"sprite_name"`
	GitTokenEnv   string `toml:"git_token_env"`
	MaxConcurrent int    `toml:"max_concurrent"`
}

type CursorConfig struct {
	APIKeyEnv     string `toml:"api_key_env"`
	BaseURL       string `toml:"base_url"`
	Repository    string `toml:"repository"`
	MaxConcurrent int    `toml:"max_concurrent"`
}

// ServerConfig controls the web UI server.
type ServerConfig struct {
	// Host is the address the UI listens on: empty serves this machine
	// only (127.0.0.1); 0.0.0.0 serves the local network too.
	Host    string `toml:"host"`
	Port    int    `toml:"port"`
	Enabled *bool  `toml:"enabled"` // nil = auto (enabled in interactive terminals)
}

type DiagnosticSeverity string

const (
	DiagnosticSeverityFatal   DiagnosticSeverity = "fatal"
	DiagnosticSeverityWarning DiagnosticSeverity = "warning"
)

type ConfigDiagnostic struct {
	FieldPath string
	Message   string
	Severity  DiagnosticSeverity
	Fix       string
	Code      string
	Meta      map[string]string
}

const (
	DiagnosticCodeRoutingDefaultsMissing = "routing_defaults_missing"
	DiagnosticCodeAgentDirMissing        = "agent_dir_missing"
	DiagnosticCodeProviderUnknown        = "provider_unknown"
	DiagnosticCodeRuntimeDefaultUnknown  = "runtime_default_unknown"
	// DiagnosticCodeRuntimeDeliveryUnsupported warns that runtime.default
	// names a runtime delivery orders cannot run on.
	DiagnosticCodeRuntimeDeliveryUnsupported = "runtime_delivery_unsupported"
	DiagnosticCodeConfigFieldRemoved         = "config_field_removed"
	DiagnosticCodeConfigFieldUnknown         = "config_field_unknown"
	DiagnosticCodeConfigValueNormalized      = "config_value_normalized"
	DiagnosticCodeProofIOSInvalid            = "proof_ios_invalid"
	DiagnosticCodeProofFeatureMapInvalid     = "proof_feature_map_invalid"
	DiagnosticCodeEnforceRatchetInvalid      = "enforce_ratchet_invalid"
	DiagnosticCodeEnforceGlobInvalid         = "enforce_glob_invalid"
	DiagnosticCodeLinearTargetConflict       = "tracker_linear_target_conflict"
	DiagnosticCodeLinearStateUnknown         = "tracker_linear_state_unknown"
)

type ValidationResult struct {
	Diagnostics []ConfigDiagnostic
}

func (r ValidationResult) CanSpawn() bool {
	return len(r.Fatals()) == 0
}

func (r ValidationResult) Fatals() []ConfigDiagnostic {
	return filterDiagnostics(r.Diagnostics, DiagnosticSeverityFatal)
}

func (r ValidationResult) Warnings() []ConfigDiagnostic {
	return filterDiagnostics(r.Diagnostics, DiagnosticSeverityWarning)
}

func filterDiagnostics(in []ConfigDiagnostic, severity DiagnosticSeverity) []ConfigDiagnostic {
	out := make([]ConfigDiagnostic, 0, len(in))
	for _, diagnostic := range in {
		if diagnostic.Severity == severity {
			out = append(out, diagnostic)
		}
	}
	return out
}

// DefaultConfig returns the full no-config-file defaults.
func DefaultConfig() Config {
	return Config{
		Routing: RoutingConfig{
			Defaults: ModelPolicy{
				Provider: "claude",
				Model:    "claude-opus-5-5",
			},
		},
		Skills: SkillsConfig{
			Paths: defaultSkillPaths(),
		},
		Mode: defaultMode,
		Concurrency: ConcurrencyConfig{
			MaxConcurrency: defaultMaxConcurrency,
		},
		Agents: AgentsConfig{},
		Runtime: RuntimeConfig{
			Default: "process",
			Sprites: SpritesConfig{MaxConcurrent: 50},
			Cursor:  CursorConfig{MaxConcurrent: 10},
		},
		Server: ServerConfig{
			Port: 3000,
		},
		GitHub: GitHubConfig{
			DraftPROnStart: defaultGitHubDraftPROnStart,
			Remote:         defaultGitHubRemote,
			Base:           defaultGitHubBase,
		},
		Tracker: TrackerConfig{Linear: defaultLinearConfig()},
		Polling: defaultPollingConfig(),
		Enforce: EnforceConfig{Ratchet: DefaultRatchetPatterns(), SourceExtensions: DefaultSourceExtensions()},
	}
}

func defaultPollingConfig() PollingConfig {
	return PollingConfig{RawInterval: DefaultPollingInterval.String(), Interval: DefaultPollingInterval}
}

func defaultLinearConfig() LinearConfig {
	return LinearConfig{
		Label:          defaultLinearLabel,
		EligibleStates: []string{defaultLinearEligibleState},
		APIKeyEnv:      defaultLinearAPIKeyEnv,
	}
}

func defaultSkillPaths() []string {
	return []string{paths.SkillsRel, "~/.polaris/skills"}
}

func (c Config) AvailableRuntimes() []string {
	available := []string{"process"}
	if c.Runtime.spritesDefined && c.Runtime.Sprites.Token() != "" {
		available = append(available, "sprites")
	}
	if c.Runtime.cursorDefined && c.Runtime.Cursor.APIKey() != "" {
		available = append(available, "cursor")
	}
	return available
}

func (c SpritesConfig) Token() string {
	key := strings.TrimSpace(c.TokenEnv)
	if key == "" {
		key = "SPRITES_TOKEN"
	}
	return strings.TrimSpace(os.Getenv(key))
}

func (c SpritesConfig) GitToken() string {
	key := strings.TrimSpace(c.GitTokenEnv)
	if key == "" {
		key = "GITHUB_TOKEN"
	}
	return strings.TrimSpace(os.Getenv(key))
}

func (c CursorConfig) APIKey() string {
	key := strings.TrimSpace(c.APIKeyEnv)
	if key == "" {
		key = "CURSOR_API_KEY"
	}
	return strings.TrimSpace(os.Getenv(key))
}
