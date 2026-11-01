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
