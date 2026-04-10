package config

import (
	"testing"
)

func TestGitHubConfigDefaults(t *testing.T) {
	want := GitHubConfig{DraftPROnStart: true, Remote: "origin", Base: "main"}

	if got := DefaultConfig().GitHub; got != want {
		t.Fatalf("DefaultConfig().GitHub = %#v, want %#v", got, want)
	}

	parsed, err := Parse([]byte("mode = \"auto\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.GitHub != want {
		t.Fatalf("parsed GitHub without [github] = %#v, want %#v", parsed.GitHub, want)
	}

	partial, err := Parse([]byte("[github]\nbase = \"develop\"\n"))
	if err != nil {
		t.Fatalf("Parse partial: %v", err)
	}
	wantPartial := GitHubConfig{DraftPROnStart: true, Remote: "origin", Base: "develop"}
	if partial.GitHub != wantPartial {
		t.Fatalf("parsed partial [github] = %#v, want %#v", partial.GitHub, wantPartial)
	}
}

func TestGitHubConfigExplicitValues(t *testing.T) {
	payload := `
[github]
draft_pr_on_start = false
remote = " upstream "
base = "trunk"
`
	cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := GitHubConfig{DraftPROnStart: false, Remote: "upstream", Base: "trunk"}
	if cfg.GitHub != want {
		t.Fatalf("GitHub = %#v, want %#v", cfg.GitHub, want)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %#v", diagnostics)
	}
}

func TestGitHubConfigBlankValuesNormalized(t *testing.T) {
	payload := `
[github]
remote = "  "
base = ""
`
	cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.GitHub.Remote != "origin" || cfg.GitHub.Base != "main" {
		t.Fatalf("GitHub = %#v, want origin/main fallbacks", cfg.GitHub)
	}

	got := map[string]string{}
	for _, d := range diagnostics {
		got[d.FieldPath] = d.Code
	}
	for _, field := range []string{"github.remote", "github.base"} {
		if got[field] != DiagnosticCodeConfigValueNormalized {
			t.Fatalf("diagnostic for %s = %q, want %q (all: %#v)", field, got[field], DiagnosticCodeConfigValueNormalized, diagnostics)
		}
	}
}

func TestGitHubConfigUnknownFieldWarns(t *testing.T) {
	_, diagnostics, err := parseWithDiagnostics([]byte("[github]\nmerge = true\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, d := range diagnostics {
		if d.FieldPath == "github.merge" && d.Code == DiagnosticCodeConfigFieldUnknown {
			return
		}
	}
	t.Fatalf("expected unknown-field warning for github.merge, got %#v", diagnostics)
}
