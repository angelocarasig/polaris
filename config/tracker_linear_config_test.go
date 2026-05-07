package config

import (
	"reflect"
	"testing"
)

func TestLinearConfigDefaults(t *testing.T) {
	want := LinearConfig{Label: "polaris", EligibleStates: []string{"Todo"}, APIKeyEnv: "LINEAR_API_KEY"}

	if got := DefaultConfig().Tracker.Linear; !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultConfig().Tracker.Linear = %#v, want %#v", got, want)
	}
	if DefaultConfig().Tracker.Linear.Enabled() {
		t.Fatal("default Linear config is enabled, want disabled")
	}

	parsed, err := Parse([]byte("mode = \"auto\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reflect.DeepEqual(parsed.Tracker.Linear, want) {
		t.Fatalf("parsed Linear without section = %#v, want %#v", parsed.Tracker.Linear, want)
	}

	team, err := Parse([]byte("[tracker.linear]\nteam = \" ENG \"\n"))
	if err != nil {
		t.Fatalf("Parse team: %v", err)
	}
	wantTeam := want
	wantTeam.Team = "ENG"
	if !reflect.DeepEqual(team.Tracker.Linear, wantTeam) {
		t.Fatalf("parsed team-only Linear = %#v, want %#v", team.Tracker.Linear, wantTeam)
	}
	if !team.Tracker.Linear.Enabled() {
		t.Fatal("Linear with a team is disabled, want enabled")
	}
}

func TestLinearConfigExplicitValues(t *testing.T) {
	payload := `
[tracker.linear]
project = "a1b2c3"
label = "bot"
eligible_states = ["Todo", " Ready "]
api_key_env = "MY_LINEAR_KEY"

[tracker.linear.states]
merging = "Ship it"
In_Review = "Review"
`
	cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := LinearConfig{
		Project:        "a1b2c3",
		Label:          "bot",
		EligibleStates: []string{"Todo", "Ready"},
		States:         map[string]string{"merging": "Ship it", "in_review": "Review"},
		APIKeyEnv:      "MY_LINEAR_KEY",
	}
	if !reflect.DeepEqual(cfg.Tracker.Linear, want) {
		t.Fatalf("Linear = %#v, want %#v", cfg.Tracker.Linear, want)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %#v", diagnostics)
	}
	if fatals := Validate(cfg).Fatals(); len(fatals) != 0 {
		t.Fatalf("unexpected fatals: %#v", fatals)
	}
}

func TestLinearConfigBlankValuesNormalized(t *testing.T) {
	payload := `
[tracker.linear]
team = "ENG"
label = " "
eligible_states = [" "]
api_key_env = ""

[tracker.linear.states]
blocked = "Blocked"
nonsense = "X"
done = " "
`
	cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := LinearConfig{Team: "ENG", Label: "polaris", EligibleStates: []string{"Todo"}, APIKeyEnv: "LINEAR_API_KEY"}
	if !reflect.DeepEqual(cfg.Tracker.Linear, want) {
		t.Fatalf("Linear = %#v, want %#v", cfg.Tracker.Linear, want)
	}
	codes := map[string]int{}
	for _, d := range diagnostics {
		if d.Severity != DiagnosticSeverityWarning {
			t.Fatalf("diagnostic %#v severity = %q, want warning", d, d.Severity)
		}
		codes[d.Code]++
	}
	if codes[DiagnosticCodeConfigValueNormalized] != 3 || codes[DiagnosticCodeLinearStateUnknown] != 3 {
		t.Fatalf("diagnostic codes = %v, want 3 normalized and 3 unknown-state", codes)
	}
}

func TestLinearConfigDuplicateStateNamesKeepFirstSortedKey(t *testing.T) {
	payload := `
[tracker.linear]
team = "ENG"

[tracker.linear.states]
rework = "Review"
merging = "review"
in_review = "Review"
done = "Shipped"
`
	for range 20 {
		cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		want := map[string]string{"in_review": "Review", "done": "Shipped"}
		if !reflect.DeepEqual(cfg.Tracker.Linear.States, want) {
			t.Fatalf("States = %#v, want %#v", cfg.Tracker.Linear.States, want)
		}
		if len(diagnostics) != 2 {
			t.Fatalf("diagnostics = %#v, want 2 duplicate warnings", diagnostics)
		}
		for i, field := range []string{"tracker.linear.states.merging", "tracker.linear.states.rework"} {
			if d := diagnostics[i]; d.FieldPath != field || d.Code != DiagnosticCodeLinearStateUnknown || d.Severity != DiagnosticSeverityWarning {
				t.Fatalf("diagnostic %d = %#v, want a warning on %s", i, d, field)
			}
		}
	}
}

func TestLinearConfigTeamAndProjectIsFatal(t *testing.T) {
	cfg, err := Parse([]byte("[tracker.linear]\nteam = \"ENG\"\nproject = \"a1b2c3\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fatals := Validate(cfg).Fatals()
	if len(fatals) != 1 || fatals[0].Code != DiagnosticCodeLinearTargetConflict || fatals[0].FieldPath != "tracker.linear" {
		t.Fatalf("fatals = %#v, want one %s on tracker.linear", fatals, DiagnosticCodeLinearTargetConflict)
	}
}
