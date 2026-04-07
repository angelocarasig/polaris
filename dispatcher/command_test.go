package dispatcher

import (
	"slices"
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
