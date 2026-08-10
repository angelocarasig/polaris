package dispatcher

import (
	"slices"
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
