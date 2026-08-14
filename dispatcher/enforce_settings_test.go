package dispatcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/enforce"
)

// TestBuildCmdInstallsEnforcementHooks checks that a Claude session gets the
// enforcement hooks through --settings, calling the loop's own binary.
func TestBuildCmdInstallsEnforcementHooks(t *testing.T) {
	req := DispatchRequest{Name: "cook-a", Prompt: "p", Provider: "claude", Model: "m", WorktreePath: "/w"}
	tests := []struct {
		name       string
		polarisBin string
		provider   string
		want       string
	}{
		{"claude with the polaris binary", "/usr/local/bin/polaris", "claude", enforce.SessionSettings("/usr/local/bin/polaris")},
		{"no polaris binary", "", "claude", ""},
		{"codex has no Claude hooks", "/usr/local/bin/polaris", "codex", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewProcessDispatcher(ProcessDispatcherConfig{PolarisBin: tt.polarisBin, RuntimeKind: "process"})
			r := req
			r.Provider = tt.provider
			cmd, err := d.buildCmd(r, "")
			if err != nil {
				t.Fatalf("buildCmd: %v", err)
			}
			got := ""
			if i := slices.Index(cmd.Args, "--settings"); i >= 0 && i+1 < len(cmd.Args) {
				got = cmd.Args[i+1]
			}
			if got != tt.want {
				t.Fatalf("--settings = %q, want %q (args %q)", got, tt.want, cmd.Args)
			}
		})
	}
}

// TestBuildCmdMergesUserSettingsWithTheHooks gives a session one --settings:
// the user's from [agents.claude] args, in any form, with the enforcement
// hooks merged in, so neither replaces the other.
func TestBuildCmdMergesUserSettingsWithTheHooks(t *testing.T) {
	const user = `{"model":"claude-sonnet-5-5"}`
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := enforce.MergeSettings(user, "/usr/local/bin/polaris")
	if err != nil {
		t.Fatalf("MergeSettings: %v", err)
	}
	req := DispatchRequest{Name: "cook-a", Prompt: "p", Provider: "claude", Model: "m", WorktreePath: "/w"}
	for name, args := range map[string][]string{
		"JSON argument": {"--verbose", "--settings", user, "--debug"},
		"joined JSON":   {"--settings=" + user},
		"file argument": {"--settings", file},
		"joined file":   {"--settings=" + file},
	} {
		t.Run(name, func(t *testing.T) {
			d := NewProcessDispatcher(ProcessDispatcherConfig{
				PolarisBin:      "/usr/local/bin/polaris",
				RuntimeKind:     "process",
				ProviderConfigs: ProviderConfigs{Claude: ProviderConfig{Args: args}},
			})
			cmd, err := d.buildCmd(req, "")
			if err != nil {
				t.Fatalf("buildCmd: %v", err)
			}
			var settings []string
			for i, arg := range cmd.Args {
				if arg == "--settings" && i+1 < len(cmd.Args) {
					settings = append(settings, cmd.Args[i+1])
				}
				if strings.HasPrefix(arg, "--settings=") {
					settings = append(settings, arg)
				}
			}
			if len(settings) != 1 || settings[0] != want {
				t.Fatalf("--settings = %q, want only %q (args %q)", settings, want, cmd.Args)
			}
		})
	}

	d := NewProcessDispatcher(ProcessDispatcherConfig{
		PolarisBin:      "/usr/local/bin/polaris",
		RuntimeKind:     "process",
		ProviderConfigs: ProviderConfigs{Claude: ProviderConfig{Args: []string{"--settings", filepath.Join(t.TempDir(), "missing.json")}}},
	})
	if _, err := d.buildCmd(req, ""); err == nil || !strings.Contains(err.Error(), "agents.claude") {
		t.Fatalf("err = %v, want unreadable user settings reported", err)
	}
}
