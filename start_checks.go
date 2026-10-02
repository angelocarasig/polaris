package main

import (
	"os"
	"path/filepath"

	"github.com/angelocarasig/polaris/config"
)

// skillHomes are the directories Claude Code reads skills from: the user's
// (~/.claude, or $CLAUDE_CONFIG_DIR when set) and the project's (.claude).
type skillHomes struct {
	home, project, claudeConfig string
}

// skillDirs are the user's skills, in $CLAUDE_CONFIG_DIR when it is set and
// ~/.claude otherwise, as Claude Code reads them, then the project's.
func (h skillHomes) skillDirs() []string {
	user := filepath.Join(h.home, ".claude")
	if h.claudeConfig != "" {
		user = h.claudeConfig
	}
	return []string{filepath.Join(user, "skills"), filepath.Join(h.project, ".claude", "skills")}
}

func (h skillHomes) hasSkill(name string) bool {
	for _, dir := range h.skillDirs() {
		if _, err := os.Stat(filepath.Join(dir, name, "SKILL.md")); err == nil {
			return true
		}
	}
	return false
}

// toolWarnings lists what the machine lacks for the project's proof, each
// with its fix.
func toolWarnings(cfg config.Config, homes skillHomes) []string {
	var warnings []string
	// Pilots drive simulators with AXe's agent mode, whose contract lives in
	// its official skill.
	if cfg.Proof.IOS != nil && !homes.hasSkill("axe") {
		warnings = append(warnings, "the official AXe skill is not installed, so pilots drive the simulator without its agent-mode guide: run `axe init --client claude`")
	}
	return warnings
}
