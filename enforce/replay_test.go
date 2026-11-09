package enforce

import (
	"encoding/json"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
)

// TestReplayJudgesRecordedCallsLikeTheHook replays recorded tool calls
// through the hook's rules with the leases held at the time.
func TestReplayJudgesRecordedCallsLikeTheHook(t *testing.T) {
	cfg := config.EnforceConfig{}
	teacher := Caller{OrderID: "ALE-1", AgentID: "teacher-1", Role: "teacher", Scratch: "/rt/orders/ALE-1/agents/teacher-1/scratch"}
	student := Caller{OrderID: "ALE-1", AgentID: "student-1", Role: "student", Scratch: "/rt/orders/ALE-1/agents/student-1/scratch"}
	leases := []state.SimLease{{OrderID: "ALE-1", AgentID: "teacher-1", Name: "polaris-x-ALE-1-teacher-1", Status: state.SimHeld, UDID: "20D43D75-339D-49F9-A0B0-850C89199DFA"}}
	input := func(v map[string]string) json.RawMessage {
		data, _ := json.Marshal(v)
		return data
	}
	cases := []struct {
		name   string
		who    Caller
		tool   string
		input  map[string]string
		rule   string
		leases []state.SimLease
	}{
		{"teacher draft in its folder", teacher, "Write", map[string]string{"file_path": "/rt/orders/ALE-1/agents/teacher-1/drafts/A.swift"}, RuleSourceWrite, nil},
		{"teacher draft in scratch", teacher, "Edit", map[string]string{"file_path": "/rt/orders/ALE-1/agents/teacher-1/scratch/A.swift"}, RuleSourceWrite, nil},
		{"teacher instructions", teacher, "Write", map[string]string{"file_path": "/rt/orders/ALE-1/agents/teacher-1/instructions.md"}, "", nil},
		{"own worktree", student, "Bash", map[string]string{"command": "git worktree add /tmp/x HEAD"}, RuleGitWorktree, nil},
		{"student writes source", student, "Write", map[string]string{"file_path": "Zoom.swift"}, "", nil},
		{"teacher's simulator", student, "Bash", map[string]string{"command": "SIM=20D43D75-339D-49F9-A0B0-850C89199DFA; xcodebuild test -destination id=$SIM"}, RuleSimulator, leases},
		{"own simulator", teacher, "Bash", map[string]string{"command": "xcodebuild test -destination id=20D43D75-339D-49F9-A0B0-850C89199DFA"}, "", leases},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := Replay(cfg, tc.who, tc.tool, "/wt", input(tc.input), tc.leases)
			if tc.rule == "" && ok || tc.rule != "" && r.Rule != tc.rule {
				t.Fatalf("got %+v (%v), want rule %q", r, ok, tc.rule)
			}
		})
	}
	if got := BashWrites("make > /tmp/a.log", func(p string) bool { return p == "/tmp/a.log" }); got != "/tmp/a.log" {
		t.Fatalf("BashWrites = %q", got)
	}
}
