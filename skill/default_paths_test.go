package skill

import (
	"path/filepath"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func TestDefaultSkillPathsProjectOverridesShared(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(project)

	projectSkills := filepath.Join(project, ".polaris", "skills")
	sharedSkills := filepath.Join(home, ".polaris", "skills")
	writeSkillFile(t, filepath.Join(sharedSkills, "review", "SKILL.md"), "# shared review")
	writeSkillFile(t, filepath.Join(sharedSkills, "debug", "SKILL.md"), "# shared debug")
	writeSkillFile(t, filepath.Join(projectSkills, "review", "SKILL.md"), "# project review")

	resolver := Resolver{SearchPaths: config.DefaultConfig().Skills.Paths}

	got, err := resolver.Resolve("review")
	if err != nil {
		t.Fatalf("Resolve review: %v", err)
	}
	if canonical(t, got.SourcePath) != canonical(t, projectSkills) {
		t.Fatalf("review source = %q, want project %q", got.SourcePath, projectSkills)
	}

	got, err = resolver.Resolve("debug")
	if err != nil {
		t.Fatalf("Resolve debug: %v", err)
	}
	if canonical(t, got.SourcePath) != canonical(t, sharedSkills) {
		t.Fatalf("debug source = %q, want shared %q", got.SourcePath, sharedSkills)
	}

	skills, err := resolver.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("List returned %d skills, want 2 (each once): %+v", len(skills), skills)
	}
}

func TestDefaultSkillPathsMissingSharedFolderIsSkipped(t *testing.T) {
	home := t.TempDir() // no .polaris/skills inside
	project := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(project)

	projectSkills := filepath.Join(project, ".polaris", "skills")
	writeSkillFile(t, filepath.Join(projectSkills, "review", "SKILL.md"), "# project review")

	resolver := Resolver{SearchPaths: config.DefaultConfig().Skills.Paths}

	if _, err := resolver.Resolve("review"); err != nil {
		t.Fatalf("Resolve review: %v", err)
	}
	skills, err := resolver.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("List returned %d skills, want 1", len(skills))
	}
}

func writeSkillFile(t *testing.T, path, content string) {
	t.Helper()
	mustMkdirAll(t, filepath.Dir(path))
	mustWriteFile(t, path, content)
}

func canonical(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("EvalSymlinks %s: %v", p, err)
	}
	return resolved
}
