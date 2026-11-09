package loop

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	agentwatch "github.com/angelocarasig/polaris/agent"
)

// scratchEnv is the environment variable naming a session's private
// scratch directory: where its skill keeps logs, test results, lease notes
// and temporary files instead of a shared /tmp path another session could
// write too.
const scratchEnv = "POLARIS_SCRATCH"

// agentScratchDir is an agent's scratch directory, beside its brief and
// report; every session of the agent shares it.
func agentScratchDir(runtimeDir, orderID, agentID string) string {
	return filepath.Join(agentwatch.AgentDir(runtimeDir, orderID, agentID), "scratch")
}

// stageScratchDir is the scratch directory of an order's stage; every
// attempt of the stage shares it.
func stageScratchDir(runtimeDir, orderID string, stageIndex int) string {
	return filepath.Join(agentwatch.OrderDir(runtimeDir, orderID), "stages", strconv.Itoa(stageIndex), "scratch")
}

// ensureScratch creates the scratch directory env names, if any, so it
// exists before the session starts.
func ensureScratch(env map[string]string) error {
	dir := strings.TrimSpace(env[scratchEnv])
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create scratch directory: %w", err)
	}
	return nil
}
