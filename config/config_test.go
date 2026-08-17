package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultConfigValues(t *testing.T) {
	config := DefaultConfig()

	if got := strings.Join(config.Skills.Paths, ","); got != ".polaris/skills,~/.polaris/skills" {
		t.Fatalf("skills.paths default = %q", got)
	}
	if config.Routing.Defaults.Provider != "claude" {
		t.Fatalf("routing.defaults.provider default = %q", config.Routing.Defaults.Provider)
	}
	if config.Routing.Defaults.Model != "claude-opus-5-5" {
		t.Fatalf("routing.defaults.model default = %q", config.Routing.Defaults.Model)
	}
	if config.Mode != "supervised" {
		t.Fatalf("mode default = %q, want supervised", config.Mode)
	}
	// max_concurrency counts tickets (orders a driver works at once).
	if config.Concurrency.MaxConcurrency != 3 {
		t.Fatalf("concurrency.max_concurrency default = %d, want 3", config.Concurrency.MaxConcurrency)
	}
	if config.Agents.Claude.Path != "" || config.Agents.Codex.Path != "" {
		t.Fatalf("agent path defaults should be empty: %#v", config.Agents)
	}
	if config.Runtime.Default != "process" {
		t.Fatalf("runtime.default = %q, want process", config.Runtime.Default)
	}
	if config.Runtime.Process.MaxConcurrent != 4 {
		t.Fatalf("runtime.process.max_concurrent default = %d, want 4", config.Runtime.Process.MaxConcurrent)
	}
	if config.Runtime.Sprites.MaxConcurrent != 50 {
		t.Fatalf("runtime.sprites.max_concurrent default = %d, want 50", config.Runtime.Sprites.MaxConcurrent)
	}
	if config.Runtime.Cursor.MaxConcurrent != 10 {
		t.Fatalf("runtime.cursor.max_concurrent default = %d, want 10", config.Runtime.Cursor.MaxConcurrent)
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "polaris.toml")

	config, validation, err := Load(path)
	if err != nil {
		t.Fatalf("Load missing config: %v", err)
	}
	if config.Routing.Defaults.Provider != defaultRoutingProvider {
		t.Fatalf("routing.defaults.provider = %q, want %q", config.Routing.Defaults.Provider, defaultRoutingProvider)
	}
	if len(validation.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", validation.Diagnostics)
	}
}

func TestParseConfigRoundTrip(t *testing.T) {
	tomlPayload := `
[routing.defaults]
provider = "codex"
model = "gpt-5.4"

[skills]
paths = [".agents/skills"]

[concurrency]
max_concurrency = 2
`

	config, err := Parse([]byte(tomlPayload))
	if err != nil {
		t.Fatalf("Parse config: %v", err)
	}

	if config.Routing.Defaults.Provider != "codex" {
		t.Fatalf("routing.defaults.provider = %q", config.Routing.Defaults.Provider)
	}
	if config.Mode != "supervised" {
		t.Fatalf("expected default mode=supervised, got %q", config.Mode)
	}
	if config.Concurrency.MaxConcurrency != 2 {
		t.Fatalf("concurrency.max_concurrency = %d", config.Concurrency.MaxConcurrency)
	}
}

func TestParseMissingOptionalUsesDefaults(t *testing.T) {
	config, err := Parse([]byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"
`))
	if err != nil {
		t.Fatalf("Parse minimal config: %v", err)
	}

	if config.Mode != "supervised" {
		t.Fatalf("expected default mode=supervised, got %q", config.Mode)
	}
}

func TestParseInvalidValues(t *testing.T) {
	tests := []struct {
		name               string
		payload            string
		wantMode           string
		wantProvider       string
		wantMaxConcurrency int
	}{
		{
			name: "missing provider",
			payload: `
[routing.defaults]
provider = ""
model = "x"
`,
			wantProvider:       "claude",
			wantMode:           "supervised",
			wantMaxConcurrency: 3,
		},
		{
			name: "invalid mode",
			payload: `
mode = "yolo"

[routing.defaults]
provider = "claude"
model = "x"
`,
			wantMode:           "supervised",
			wantProvider:       "claude",
			wantMaxConcurrency: 3,
		},
		{
			name: "invalid max concurrency",
			payload: `
[routing.defaults]
provider = "claude"
model = "x"

[concurrency]
max_concurrency = 0
`,
			wantMode:           "supervised",
			wantProvider:       "claude",
			wantMaxConcurrency: 3,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := Parse([]byte(test.payload))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if cfg.Mode != test.wantMode {
				t.Fatalf("mode = %q, want %q", cfg.Mode, test.wantMode)
			}
			if cfg.Routing.Defaults.Provider != test.wantProvider {
				t.Fatalf("provider = %q, want %q", cfg.Routing.Defaults.Provider, test.wantProvider)
			}
			if cfg.Concurrency.MaxConcurrency != test.wantMaxConcurrency {
				t.Fatalf("max_concurrency = %d, want %d", cfg.Concurrency.MaxConcurrency, test.wantMaxConcurrency)
			}
		})
	}
}

func TestLoadWarnsOnRemovedFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "polaris.toml")
	if err := os.WriteFile(path, []byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[recovery]
max_retries = 9

[monitor]
poll_interval = "9s"

[concurrency]
max_cooks = 99
`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, validation, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Concurrency.MaxConcurrency != 3 {
		t.Fatalf("max_concurrency = %d, want default 3", cfg.Concurrency.MaxConcurrency)
	}

	foundRemoved := false
	for _, diagnostic := range validation.Warnings() {
		if diagnostic.Code == DiagnosticCodeConfigFieldRemoved {
			foundRemoved = true
			break
		}
	}
	if !foundRemoved {
		t.Fatal("expected removed-field warning diagnostics")
	}
}

func TestLoadWarnsOnRemovedAdapters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`
[adapters.backlog]
skill = "backlog"

[adapters.backlog.scripts]
sync = "scripts/sync"
`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, validation, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !validation.CanSpawn() {
		t.Fatalf("removed adapters should not block start: %+v", validation.Fatals())
	}
	warnings := validation.Warnings()
	if len(warnings) == 0 {
		t.Fatal("expected removed-field warnings for [adapters]")
	}
	want := "adapters config was removed; the backlog is .polaris/todos.md or [tracker.linear]"
	for _, diagnostic := range warnings {
		if diagnostic.Code != DiagnosticCodeConfigFieldRemoved || diagnostic.Message != want {
			t.Fatalf("diagnostic = %+v, want removed-field %q", diagnostic, want)
		}
		if !hasFieldPrefix(diagnostic.FieldPath, "adapters") {
			t.Fatalf("field path = %q, want under adapters", diagnostic.FieldPath)
		}
	}
}

func TestValidationClassification(t *testing.T) {
	oldStatPath := statPath
	statPath = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { statPath = oldStatPath })

	config := DefaultConfig()
	config.Agents.Claude.Path = "/definitely/missing/claude"

	result := Validate(config)
	if result.CanSpawn() {
		t.Fatal("CanSpawn should be false with fatal diagnostics")
	}
	if len(result.Fatals()) == 0 {
		t.Fatal("expected at least one fatal diagnostic")
	}

	foundFatal := false
	for _, diagnostic := range result.Fatals() {
		if diagnostic.FieldPath == "agents.claude.path" {
			foundFatal = true
			if diagnostic.Fix == "" {
				t.Fatal("fatal diagnostic should include fix instructions")
			}
			if diagnostic.Message == "" {
				t.Fatal("fatal diagnostic should include a message")
			}
		}
	}
	if !foundFatal {
		t.Fatal("missing expected fatal agents.claude.path diagnostic")
	}
}

func TestValidateWarnsSpritesDefaultRuntime(t *testing.T) {
	for _, tc := range []struct {
		runtime string
		want    bool
	}{
		{runtime: "sprites", want: true},
		{runtime: "Sprites", want: true},
		{runtime: "process", want: false},
		{runtime: "", want: false},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			config := DefaultConfig()
			config.Runtime.Default = tc.runtime
			result := Validate(config)
			var got *ConfigDiagnostic
			for i, d := range result.Diagnostics {
				if d.Code == DiagnosticCodeRuntimeDeliveryUnsupported {
					got = &result.Diagnostics[i]
				}
			}
			if (got != nil) != tc.want {
				t.Fatalf("runtime %q: delivery diagnostic present = %v, want %v", tc.runtime, got != nil, tc.want)
			}
			if got == nil {
				return
			}
			if got.Severity != DiagnosticSeverityWarning || got.FieldPath != "runtime.default" {
				t.Fatalf("diagnostic = %+v, want a runtime.default warning", *got)
			}
			if !strings.Contains(got.Fix, `"process"`) {
				t.Fatalf("fix = %q, want it to name the process runtime", got.Fix)
			}
			if !result.CanSpawn() {
				t.Fatal("a sprites default must not block spawning")
			}
		})
	}
}

func TestValidateFatalWhenRoutingDefaultsMissing(t *testing.T) {
	config := DefaultConfig()
	config.Routing.Defaults.Model = ""
	fatals := Validate(config).Fatals()
	if len(fatals) != 1 || fatals[0].Code != DiagnosticCodeRoutingDefaultsMissing {
		t.Fatalf("fatals = %+v, want one %s", fatals, DiagnosticCodeRoutingDefaultsMissing)
	}
	if got, want := fatals[0].Message, "routing defaults missing provider or model"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestValidateExpandsHomeInAgentPath(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	if err := os.MkdirAll(filepath.Join(homeDir, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir ~/.claude: %v", err)
	}

	config := DefaultConfig()
	config.Agents.Claude.Path = "~/.claude"

	result := Validate(config)
	for _, diagnostic := range result.Fatals() {
		if diagnostic.FieldPath == "agents.claude.path" {
			t.Fatalf("unexpected fatal diagnostic for expanded home path: %+v", diagnostic)
		}
	}
}

func TestModeFieldParsesDirectly(t *testing.T) {
	for _, mode := range []string{"auto", "supervised", "manual"} {
		t.Run(mode, func(t *testing.T) {
			config, err := Parse([]byte(`
mode = "` + mode + `"

[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"
`))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if config.Mode != mode {
				t.Fatalf("mode = %q, want %q", config.Mode, mode)
			}
		})
	}
}

func TestModeExplicitPersistsWhenSet(t *testing.T) {
	config, err := Parse([]byte(`
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if config.Mode != "supervised" {
		t.Fatalf("mode = %q, want supervised", config.Mode)
	}
}

func TestModeInvalidValueFallsBackToDefault(t *testing.T) {
	cfg, err := Parse([]byte(`
mode = "yolo"

[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Mode != "supervised" {
		t.Fatalf("mode = %q, want supervised", cfg.Mode)
	}
}

func TestLoadParsesFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "polaris.toml")
	if err := os.WriteFile(path, []byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"
`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	config, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load config: %v", err)
	}
	if config.Routing.Defaults.Provider != "claude" {
		t.Fatalf("provider = %q", config.Routing.Defaults.Provider)
	}
}

func TestAvailableRuntimesDefaultsToProcess(t *testing.T) {
	cfg := DefaultConfig()
	got := strings.Join(cfg.AvailableRuntimes(), ",")
	if got != "process" {
		t.Fatalf("available runtimes = %q, want process", got)
	}
}

func TestAvailableRuntimesIncludesSpritesWhenConfiguredAndTokenSet(t *testing.T) {
	old := os.Getenv("SPRITES_TOKEN")
	if err := os.Setenv("SPRITES_TOKEN", "token-value"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Setenv("SPRITES_TOKEN", old)
	})

	cfg, err := Parse([]byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[runtime.sprites]
sprite_name = "polaris-dev"
`))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	got := strings.Join(cfg.AvailableRuntimes(), ",")
	if got != "process,sprites" {
		t.Fatalf("available runtimes = %q, want process,sprites", got)
	}
}

func TestAvailableRuntimesSkipsSpritesWhenTokenMissing(t *testing.T) {
	old := os.Getenv("SPRITES_TOKEN")
	if err := os.Setenv("SPRITES_TOKEN", ""); err != nil {
		t.Fatalf("set env: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Setenv("SPRITES_TOKEN", old)
	})

	cfg, err := Parse([]byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[runtime.sprites]
sprite_name = "polaris-dev"
`))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	got := strings.Join(cfg.AvailableRuntimes(), ",")
	if got != "process" {
		t.Fatalf("available runtimes = %q, want process", got)
	}
}

func TestSpritesTokenReadsCustomEnvVar(t *testing.T) {
	oldA := os.Getenv("SPRITES_TOKEN")
	oldB := os.Getenv("POLARIS_SPRITES_TOKEN")
	if err := os.Setenv("SPRITES_TOKEN", "ignored"); err != nil {
		t.Fatalf("set SPRITES_TOKEN: %v", err)
	}
	if err := os.Setenv("POLARIS_SPRITES_TOKEN", "chosen"); err != nil {
		t.Fatalf("set POLARIS_SPRITES_TOKEN: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Setenv("SPRITES_TOKEN", oldA)
		_ = os.Setenv("POLARIS_SPRITES_TOKEN", oldB)
	})

	cfg := SpritesConfig{TokenEnv: "POLARIS_SPRITES_TOKEN"}
	if got := cfg.Token(); got != "chosen" {
		t.Fatalf("token = %q, want chosen", got)
	}
}

func TestParsePerRuntimeMaxConcurrent(t *testing.T) {
	cfg, err := Parse([]byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[runtime.process]
max_concurrent = 8

[runtime.sprites]
max_concurrent = 100
sprite_name = "test"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Runtime.Process.MaxConcurrent != 8 {
		t.Fatalf("runtime.process.max_concurrent = %d, want 8", cfg.Runtime.Process.MaxConcurrent)
	}
	if cfg.Runtime.Sprites.MaxConcurrent != 100 {
		t.Fatalf("runtime.sprites.max_concurrent = %d, want 100", cfg.Runtime.Sprites.MaxConcurrent)
	}
	// Cursor was not set — should get default.
	if cfg.Runtime.Cursor.MaxConcurrent != 10 {
		t.Fatalf("runtime.cursor.max_concurrent = %d, want 10", cfg.Runtime.Cursor.MaxConcurrent)
	}
}

func TestLoadWarnsOnNormalizedRuntimeDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "polaris.toml")
	if err := os.WriteFile(path, []byte(`
[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[runtime]
default = "tmux"
`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, validation, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Runtime.Default != "process" {
		t.Fatalf("runtime.default = %q, want process", cfg.Runtime.Default)
	}
	found := false
	for _, w := range validation.Warnings() {
		if w.FieldPath == "runtime.default" && w.Code == DiagnosticCodeConfigValueNormalized {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected normalized runtime.default warning")
	}
}

func TestMaxConcurrentForLookup(t *testing.T) {
	rc := RuntimeConfig{
		Process: ProcessConfig{MaxConcurrent: 4},
		Sprites: SpritesConfig{MaxConcurrent: 50},
		Cursor:  CursorConfig{MaxConcurrent: 10},
	}
	tests := []struct {
		name string
		want int
	}{
		{"process", 4},
		{"Process", 4},
		{"sprites", 50},
		{"SPRITES", 50},
		{"cursor", 10},
		{"unknown", 0},
	}
	for _, tt := range tests {
		if got := rc.MaxConcurrentFor(tt.name); got != tt.want {
			t.Errorf("MaxConcurrentFor(%q) = %d, want %d", tt.name, got, tt.want)
		}
	}
}
