package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func installAXeSkill(t *testing.T, skillsDir string) {
	t.Helper()
	skill := filepath.Join(skillsDir, "axe", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("---\nname: axe\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestStartWarnsWithoutTheAXeSkill warns an iOS project whose machine
// lacks the official AXe skill, which pilots drive the simulator with,
// and names the fix. The skill counts installed for the user (~/.claude,
// or $CLAUDE_CONFIG_DIR) or for the project (.claude/skills).
func TestStartWarnsWithoutTheAXeSkill(t *testing.T) {
	ios := config.DefaultConfig()
	ios.Proof.IOS = &config.IOSProofConfig{Project: "App.xcodeproj", Scheme: "App"}
	none := skillHomes{home: t.TempDir(), project: t.TempDir()}

	warnings := toolWarnings(ios, none)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "AXe skill") || !strings.Contains(warnings[0], "axe init --client claude") {
		t.Fatalf("warnings = %q, want the missing AXe skill and its fix", warnings)
	}
	if got := toolWarnings(config.DefaultConfig(), none); len(got) != 0 {
		t.Fatalf("warnings without [proof.ios] = %q, want none", got)
	}

	for name, homes := range map[string]func() skillHomes{
		"user": func() skillHomes {
			h := skillHomes{home: t.TempDir(), project: t.TempDir()}
			installAXeSkill(t, filepath.Join(h.home, ".claude", "skills"))
			return h
		},
		"CLAUDE_CONFIG_DIR": func() skillHomes {
			h := skillHomes{home: t.TempDir(), project: t.TempDir(), claudeConfig: t.TempDir()}
			installAXeSkill(t, filepath.Join(h.claudeConfig, "skills"))
			return h
		},
		"project": func() skillHomes {
			h := skillHomes{home: t.TempDir(), project: t.TempDir()}
			installAXeSkill(t, filepath.Join(h.project, ".claude", "skills"))
			return h
		},
	} {
		if got := toolWarnings(ios, homes()); len(got) != 0 {
			t.Errorf("warnings with the skill installed for the %s = %q, want none", name, got)
		}
	}

	// With $CLAUDE_CONFIG_DIR set, Claude Code reads it instead of
	// ~/.claude, so a skill in ~/.claude does not count.
	replaced := skillHomes{home: t.TempDir(), project: t.TempDir(), claudeConfig: t.TempDir()}
	installAXeSkill(t, filepath.Join(replaced.home, ".claude", "skills"))
	if got := toolWarnings(ios, replaced); len(got) != 1 {
		t.Errorf("warnings with the skill only in ~/.claude while CLAUDE_CONFIG_DIR is set = %q, want the warning", got)
	}
}
