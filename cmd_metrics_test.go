package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
)

// TestMetricsSourceMeasuresTheBaseBranch points the dashboard's metrics at
// the remote's base branch when the checkout has it (merges land there),
// else the local one, and at the audit skill's comment check.
func TestMetricsSourceMeasuresTheBaseBranch(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	skills := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(filepath.Join(skills, "audit", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(skills, "audit", "SKILL.md"), "---\nname: audit\n---\n")
	cfg := config.Config{GitHub: config.GitHubConfig{Remote: "origin", Base: "main"}, Skills: config.SkillsConfig{Paths: []string{skills}},
		Enforce: config.EnforceConfig{Ratchet: config.DefaultRatchetPatterns()}}

	src := newMetricsSource(dir, paths.New(dir), cfg, nil)
	if src.Ref != "main" || src.RepoDir != dir || src.RuntimeDir != paths.New(dir).State {
		t.Fatalf("source = %+v, want the local main", src)
	}
	if want := filepath.Join(skills, "audit", "scripts", "comments.sh"); src.CommentScript != want {
		t.Fatalf("comment script = %q, want %q", src.CommentScript, want)
	}
	if src.GitHub != nil || len(src.Ratchet) != 3 {
		t.Fatalf("source = %+v, want no GitHub and the ratchet patterns", src)
	}

	gitT(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if src := newMetricsSource(dir, paths.New(dir), cfg, nil); src.Ref != "origin/main" {
		t.Fatalf("ref = %q, want origin/main once the checkout has it", src.Ref)
	}

	cfg.Skills.Paths = nil
	if src := newMetricsSource(dir, paths.New(dir), cfg, nil); src.CommentScript != "" {
		t.Fatalf("comment script = %q, want none without the audit skill", src.CommentScript)
	}
}
