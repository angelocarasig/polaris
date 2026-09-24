package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

// TestStartWarnsWithoutTheAXeSkill warns an iOS project whose machine
// lacks the official AXe skill, which pilots drive the simulator with,
// and names the fix.
func TestStartWarnsWithoutTheAXeSkill(t *testing.T) {
	ios := config.DefaultConfig()
	ios.Proof.IOS = &config.IOSProofConfig{Project: "App.xcodeproj", Scheme: "App"}
	home := t.TempDir()

	warnings := toolWarnings(ios, home)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "AXe skill") || !strings.Contains(warnings[0], "axe init --client claude") {
		t.Fatalf("warnings = %q, want the missing AXe skill and its fix", warnings)
	}

	if got := toolWarnings(config.DefaultConfig(), home); len(got) != 0 {
		t.Fatalf("warnings without [proof.ios] = %q, want none", got)
	}

	skill := filepath.Join(home, ".claude", "skills", "axe", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("---\nname: axe\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := toolWarnings(ios, home); len(got) != 0 {
		t.Fatalf("warnings with the skill installed = %q, want none", got)
	}
}
