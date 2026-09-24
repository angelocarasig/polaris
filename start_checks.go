package main

import (
	"os"
	"path/filepath"

	"github.com/angelocarasig/polaris/config"
)

// toolWarnings lists what the machine lacks for the project's proof, each
// with its fix. home is the user's home directory.
func toolWarnings(cfg config.Config, home string) []string {
	var warnings []string
	if cfg.Proof.IOS != nil {
		// Pilots drive simulators with AXe's agent mode, whose contract
		// lives in its official skill.
		if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "axe", "SKILL.md")); err != nil {
			warnings = append(warnings, "the official AXe skill is not installed, so pilots drive the simulator without its agent-mode guide: run `axe init --client claude`")
		}
	}
	return warnings
}
