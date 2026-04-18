// Package skills_test checks the shared skills library that polaris skills
// install links into ~/.polaris/skills. Script golden tests for library
// skills live here too.
package skills_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/skill"
)

// TestLibrarySkillsParse checks that every library skill has valid
// frontmatter whose name matches its folder, so it resolves under that name
// once linked.
func TestLibrarySkillsParse(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read library: %v", err)
	}
	found := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		found++
		name := entry.Name()
		meta, err := skill.Resolver{SearchPaths: []string{"."}}.ResolveWithMeta(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if meta.Frontmatter.Name != name {
			t.Errorf("%s: frontmatter name = %q, want the folder name", name, meta.Frontmatter.Name)
		}
		if meta.Frontmatter.Description == "" {
			t.Errorf("%s: missing description", name)
		}
	}
	if found == 0 {
		t.Fatal("library has no skills")
	}
}

// TestLibraryStageKinds pins each delivery skill's stage_kind. quality is a
// proof stage so it runs again after rework.
func TestLibraryStageKinds(t *testing.T) {
	want := map[string]string{
		"schedule": "",
		"plan":     "work",
		"execute":  "work",
		"reflect":  "work",
		"quality":  "proof",
	}
	for name, kind := range want {
		data, err := os.ReadFile(filepath.Join(name, "SKILL.md"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		fm, _, err := skill.ParseFrontmatter(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if fm.StageKind != kind {
			t.Errorf("%s: stage_kind = %q, want %q", name, fm.StageKind, kind)
		}
		if !fm.IsTaskType() {
			t.Errorf("%s: missing schedule frontmatter; the scheduler must still see it", name)
		}
	}
}

// TestDocsAndReviseRegistration checks that docs is a schedulable proof stage
// and that revise is registered for the reducer but hidden from the
// scheduler, which must never add a rework stage itself.
func TestDocsAndReviseRegistration(t *testing.T) {
	r := skill.Resolver{SearchPaths: []string{"."}}
	names := func(metas []skill.SkillMeta) map[string]skill.Frontmatter {
		out := make(map[string]skill.Frontmatter, len(metas))
		for _, m := range metas {
			out[m.Name] = m.Frontmatter
		}
		return out
	}
	taskTypes, err := r.DiscoverTaskTypes()
	if err != nil {
		t.Fatalf("discover task types: %v", err)
	}
	registered, err := r.DiscoverRegistered()
	if err != nil {
		t.Fatalf("discover registered: %v", err)
	}
	schedulable, stages := names(taskTypes), names(registered)

	if fm, ok := schedulable["docs"]; !ok {
		t.Error("docs: not schedulable")
	} else if fm.StageKind != "proof" {
		t.Errorf("docs: stage_kind = %q, want proof so it runs again after rework", fm.StageKind)
	}
	if _, ok := schedulable["revise"]; ok {
		t.Error("revise: schedulable; only the reducer may add it")
	}
	if fm, ok := stages["revise"]; !ok {
		t.Error("revise: not registered")
	} else if fm.StageKind != "revise" {
		t.Errorf("revise: stage_kind = %q, want revise", fm.StageKind)
	}
}

// TestDocsAndReviseContracts pins the commands and markers other parts of
// Polaris depend on: the docs proof registration, and the reply marker that
// keeps revise from treating Polaris's own comments as feedback.
func TestDocsAndReviseContracts(t *testing.T) {
	want := map[string][]string{
		"docs": {
			"--kind docs",
			"--meta-json",
			"No docs impact: ",
			"stage_yield",
		},
		"revise": {
			"gh pr view \"$PR\" --json comments,reviews",
			"repos/{owner}/{repo}/pulls/$PR/comments\" --paginate",
			"reviewThreads(",
			"isResolved",
			"pulls/$PR/comments/<thread>/replies",
			"<!-- polaris:reply -->",
			"contains(\\\"<!-- polaris:\\\") | not",
			"stage_yield",
		},
	}
	for name, needles := range want {
		data, err := os.ReadFile(filepath.Join(name, "SKILL.md"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s: SKILL.md no longer contains %q", name, needle)
			}
		}
	}
}
