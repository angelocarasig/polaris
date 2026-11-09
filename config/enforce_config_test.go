package config

import (
	"reflect"
	"testing"
)

func TestEnforceDefaults(t *testing.T) {
	for name, cfg := range map[string]Config{
		"DefaultConfig":            DefaultConfig(),
		"parsed without [enforce]": mustParseEnforce(t, "mode = \"auto\"\n"),
	} {
		t.Run(name, func(t *testing.T) {
			e := cfg.Enforce
			if e.Format != "" || e.Lint != "" || e.AllowMarkdown {
				t.Fatalf("Enforce = %#v, want no format, no lint, markdown denied", e)
			}
			if !reflect.DeepEqual(e.Ratchet, DefaultRatchetPatterns()) {
				t.Fatalf("Ratchet = %#v, want the Swift seed patterns", e.Ratchet)
			}
		})
	}
	names := []string{}
	for _, p := range DefaultRatchetPatterns() {
		names = append(names, p.Name)
	}
	if want := []string{"asyncAfter", "Task.sleep", "discarded try?"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("seed pattern names = %v, want %v", names, want)
	}
}

func TestEnforceParsed(t *testing.T) {
	cfg, diagnostics, err := parseWithDiagnostics([]byte(`
[enforce]
format = " swiftformat {files} "
lint = "swiftlint lint --strict {files}"
allow_markdown = true

[[enforce.ratchet]]
name = "force unwrap"
pattern = '!\.'
glob = "*.swift"
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %#v", diagnostics)
	}
	want := EnforceConfig{
		Format:        "swiftformat {files}",
		Lint:          "swiftlint lint --strict {files}",
		AllowMarkdown: true,
		Ratchet:       []RatchetPattern{{Name: "force unwrap", Pattern: `!\.`, Glob: "*.swift"}},
		// Unset in the file, so the defaults.
		SourceExtensions: DefaultSourceExtensions(),
	}
	if !reflect.DeepEqual(cfg.Enforce, want) {
		t.Fatalf("Enforce = %#v, want %#v", cfg.Enforce, want)
	}
}

func TestEnforceCommandGlobs(t *testing.T) {
	cfg, diagnostics, err := parseWithDiagnostics([]byte(`
[enforce]
format = "swiftformat {files}"
format_glob = " App/**/*.swift "
lint = "swiftlint lint {files}"
lint_glob = "*.swift"
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %#v", diagnostics)
	}
	if cfg.Enforce.FormatGlob != "App/**/*.swift" || cfg.Enforce.LintGlob != "*.swift" {
		t.Fatalf("globs = %q, %q", cfg.Enforce.FormatGlob, cfg.Enforce.LintGlob)
	}
}

// A malformed glob turns its command off with a warning: running the command
// on every file instead could fail on files it was never meant for.
func TestEnforceMalformedCommandGlobDisablesTheCommand(t *testing.T) {
	cfg, diagnostics, err := parseWithDiagnostics([]byte(`
[enforce]
format = "swiftformat {files}"
format_glob = "["
lint = "swiftlint lint {files}"
lint_glob = "*.swift"
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Enforce.Format != "" || cfg.Enforce.Lint != "swiftlint lint {files}" {
		t.Fatalf("Enforce = %#v, want format off and lint kept", cfg.Enforce)
	}
	if len(diagnostics) != 1 || diagnostics[0].FieldPath != "enforce.format_glob" ||
		diagnostics[0].Severity != DiagnosticSeverityWarning ||
		diagnostics[0].Message != `enforce.format_glob "[" is malformed; format ignored` {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

// An explicit empty list turns the ratchet off rather than falling back to
// the seeds.
func TestEnforceEmptyRatchetKept(t *testing.T) {
	cfg := mustParseEnforce(t, "[enforce]\nratchet = []\n")
	if cfg.Enforce.Ratchet == nil || len(cfg.Enforce.Ratchet) != 0 {
		t.Fatalf("Ratchet = %#v, want an empty list", cfg.Enforce.Ratchet)
	}
}

// TestEnforceSourceExtensions defaults the source extensions, normalizes
// configured ones to a lower-case leading dot, and keeps an empty list.
func TestEnforceSourceExtensions(t *testing.T) {
	for name, cfg := range map[string]Config{
		"DefaultConfig":            DefaultConfig(),
		"parsed without [enforce]": mustParseEnforce(t, "mode = \"auto\"\n"),
	} {
		if got := cfg.Enforce.SourceExtensions; !reflect.DeepEqual(got, DefaultSourceExtensions()) {
			t.Errorf("%s: SourceExtensions = %v, want the defaults", name, got)
		}
	}
	// Scripts are not source: the driver writes verify.sh and skills ship
	// shell scripts.
	for _, ext := range DefaultSourceExtensions() {
		if ext == ".sh" || ext == ".md" {
			t.Errorf("default source extensions include %s", ext)
		}
	}
	cfg := mustParseEnforce(t, "[enforce]\nsource_extensions = [\" .Swift \", \"go\", \"\"]\n")
	if got := cfg.Enforce.SourceExtensions; !reflect.DeepEqual(got, []string{".swift", ".go"}) {
		t.Errorf("SourceExtensions = %v, want [.swift .go]", got)
	}
	cfg = mustParseEnforce(t, "[enforce]\nsource_extensions = []\n")
	if got := cfg.Enforce.SourceExtensions; got == nil || len(got) != 0 {
		t.Errorf("SourceExtensions = %#v, want an empty list", got)
	}
}

func TestEnforceInvalidRatchetPatternsDropped(t *testing.T) {
	cfg, diagnostics, err := parseWithDiagnostics([]byte(`
[[enforce.ratchet]]
name = "ok"
pattern = "sleep\\("
glob = "*.go"

[[enforce.ratchet]]
name = ""
pattern = "x"
glob = "*.go"

[[enforce.ratchet]]
name = "bad regexp"
pattern = "("
glob = "*.go"

[[enforce.ratchet]]
name = "bad glob"
pattern = "x"
glob = "["

[[enforce.ratchet]]
name = "ok"
pattern = "y"
glob = "*.go"
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := []RatchetPattern{{Name: "ok", Pattern: `sleep\(`, Glob: "*.go"}}; !reflect.DeepEqual(cfg.Enforce.Ratchet, want) {
		t.Fatalf("Ratchet = %#v, want %#v", cfg.Enforce.Ratchet, want)
	}
	var messages []string
	for _, d := range diagnostics {
		if d.FieldPath == "enforce.ratchet" && d.Code == DiagnosticCodeEnforceRatchetInvalid && d.Severity == DiagnosticSeverityWarning {
			messages = append(messages, d.Message)
		}
	}
	want := []string{
		"enforce.ratchet[1] has no name; pattern ignored",
		"enforce.ratchet[2] \"bad regexp\": pattern \"(\" is not a valid regular expression; pattern ignored",
		"enforce.ratchet[3] \"bad glob\": glob \"[\" is malformed; pattern ignored",
		"enforce.ratchet[4] \"ok\": name already used; pattern ignored",
	}
	if !reflect.DeepEqual(messages, want) {
		t.Fatalf("diagnostics = %q, want %q", messages, want)
	}
}

func mustParseEnforce(t *testing.T, raw string) Config {
	t.Helper()
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return cfg
}
