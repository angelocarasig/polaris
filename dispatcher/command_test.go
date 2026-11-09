package dispatcher

import (
	"slices"
	"strings"
	"testing"
)

func TestBuildDispatchEnvIncludesSessionEnvVars(t *testing.T) {
	req := DispatchRequest{
		WorktreePath: "/repo/.polaris/worktrees/o-1",
		Provider:     "claude",
		Model:        "claude-opus-5-5",
		EnvVars: map[string]string{
			"POLARIS_PROJECT_DIR": "/repo",
			"POLARIS_ORDER_ID":    "o-1",
			"POLARIS_STAGE_INDEX": "0",
			"POLARIS_TASK_KEY":    "execute",
			"POLARIS_SKILL_DIR":   "/skills/execute",
		},
	}

	env := buildDispatchEnv(req)

	for _, want := range []string{
		"POLARIS_WORKTREE=/repo/.polaris/worktrees/o-1",
		"POLARIS_PROJECT_DIR=/repo",
		"POLARIS_ORDER_ID=o-1",
		"POLARIS_STAGE_INDEX=0",
		"POLARIS_TASK_KEY=execute",
		"POLARIS_SKILL_DIR=/skills/execute",
	} {
		if !slices.Contains(env, want) {
			t.Errorf("dispatch env missing %q", want)
		}
	}
}

// TestBuildDispatchEnvRunsSubagentsInForeground keeps Claude's subagents in
// the foreground: a headless session that ends its turn to wait for a
// background subagent exits and kills it. An inherited value can't turn
// that off.
func TestBuildDispatchEnvRunsSubagentsInForeground(t *testing.T) {
	t.Setenv("CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", "0")

	env := buildDispatchEnv(DispatchRequest{Provider: "claude"})

	var got []string
	for _, entry := range env {
		if strings.HasPrefix(entry, "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=") {
			got = append(got, entry)
		}
	}
	if !slices.Equal(got, []string{"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1"}) {
		t.Fatalf("background tasks env = %v, want exactly =1", got)
	}
}

// TestBuildDispatchEnvLetsBashRunTenMinutes gives every session, not only
// the driver, 10-minute Bash calls: a student's `sim acquire --wait` or a
// tester's `job wait` blocks up to 9 minutes and would be cut off at
// Claude's 2-minute default. An inherited value can't shorten it.
func TestBuildDispatchEnvLetsBashRunTenMinutes(t *testing.T) {
	t.Setenv("BASH_DEFAULT_TIMEOUT_MS", "120000")

	env := buildDispatchEnv(DispatchRequest{Provider: "claude", EnvVars: map[string]string{"POLARIS_ROLE": "student"}})

	for _, name := range []string{"BASH_DEFAULT_TIMEOUT_MS", "BASH_MAX_TIMEOUT_MS"} {
		var got []string
		for _, entry := range env {
			if strings.HasPrefix(entry, name+"=") {
				got = append(got, entry)
			}
		}
		if !slices.Equal(got, []string{name + "=600000"}) {
			t.Fatalf("%s = %v, want exactly =600000", name, got)
		}
	}
}
