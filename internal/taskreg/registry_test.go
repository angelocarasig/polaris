package taskreg

import (
	"testing"

	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/skill"
)

func testSkills() []skill.SkillMeta {
	return []skill.SkillMeta{
		{
			Name: "schedule",
			Path: "/skills/schedule",
			Frontmatter: skill.Frontmatter{
				Schedule: "When the queue is empty",
			},
		},
		{
			Name: "execute",
			Path: "/skills/execute",
			Frontmatter: skill.Frontmatter{
				Schedule: "When a planned item is ready",
			},
		},
		{
			Name: "reflect",
			Path: "/skills/reflect",
			Frontmatter: skill.Frontmatter{
				Schedule: "After a cook session completes",
			},
		},
		{
			Name: "debugging",
			Path: "/skills/debugging",
			Frontmatter: skill.Frontmatter{
				Name: "debugging",
			},
		},
	}
}

func TestNewFromSkillsExcludesUtilitySkills(t *testing.T) {
	reg := NewFromSkills(testSkills())
	all := reg.All()
	if len(all) != 3 {
		t.Fatalf("types = %d, want 3", len(all))
	}
	if _, ok := reg.ByKey("debugging"); ok {
		t.Fatal("utility skill should not be in registry")
	}
}

// TestSkillPathCoversEverySkill finds the folder of any discovered skill,
// such as a role skill an agent runs, though only task types and stage
// kinds are stages.
func TestSkillPathCoversEverySkill(t *testing.T) {
	reg := NewFromSkills(testSkills())
	if path, ok := reg.SkillPath("debugging"); !ok || path != "/skills/debugging" {
		t.Fatalf("SkillPath(debugging) = %q, %v; want its folder", path, ok)
	}
	if path, ok := reg.SkillPath("execute"); !ok || path != "/skills/execute" {
		t.Fatalf("SkillPath(execute) = %q, %v; want its folder", path, ok)
	}
	if _, ok := reg.SkillPath("nosuch"); ok {
		t.Fatal("SkillPath found a skill that does not exist")
	}
	if _, ok := reg.ByKey("debugging"); ok {
		t.Fatal("a skill with no schedule or stage_kind became a stage")
	}
}

func TestNewFromSkillsRegistersStageKindOnlySkillAsUnschedulable(t *testing.T) {
	skills := append(testSkills(), skill.SkillMeta{
		Name:        "land",
		Path:        "/skills/land",
		Frontmatter: skill.Frontmatter{Name: "land", StageKind: "land"},
	})
	reg := NewFromSkills(skills)

	land, ok := reg.ByKey("land")
	if !ok {
		t.Fatal("stage_kind-only skill should be registered")
	}
	if land.Schedulable {
		t.Fatal("stage_kind-only skill should not be schedulable")
	}
	if land.StageKind != state.StageKindLand {
		t.Fatalf("stage kind = %q, want land", land.StageKind)
	}
	if _, ok := reg.ResolveStage(StageInput{TaskKey: "land"}); !ok {
		t.Fatal("land stage should resolve")
	}

	execute, _ := reg.ByKey("execute")
	if !execute.Schedulable || execute.StageKind != "" {
		t.Fatalf("execute = %+v, want schedulable with empty stage kind", execute)
	}

	for _, tt := range reg.Schedulable() {
		if tt.Key == "land" {
			t.Fatal("Schedulable() must leave out land")
		}
	}
	if got := len(reg.Schedulable()); got != 3 {
		t.Fatalf("schedulable types = %d, want 3", got)
	}
	if got := len(reg.All()); got != 4 {
		t.Fatalf("registered types = %d, want 4", got)
	}
}

func TestByKey(t *testing.T) {
	reg := NewFromSkills(testSkills())
	tt, ok := reg.ByKey("schedule")
	if !ok {
		t.Fatal("expected schedule")
	}
	if tt.Key != "schedule" {
		t.Fatalf("key = %q", tt.Key)
	}
}

func TestResolveStageByTaskKey(t *testing.T) {
	reg := NewFromSkills(testSkills())
	tt, ok := reg.ResolveStage(StageInput{TaskKey: "execute", ID: "x"})
	if !ok || tt.Key != "execute" {
		t.Fatalf("resolve by task_key = %+v, %v", tt, ok)
	}
}

func TestResolveStageBySkill(t *testing.T) {
	reg := NewFromSkills(testSkills())
	tt, ok := reg.ResolveStage(StageInput{Skill: "schedule", ID: "x"})
	if !ok || tt.Key != "schedule" {
		t.Fatalf("resolve by skill = %+v, %v", tt, ok)
	}
}

func TestResolveStageByIDPrefixNoLongerMatches(t *testing.T) {
	reg := NewFromSkills(testSkills())
	if _, ok := reg.ResolveStage(StageInput{ID: "schedule-20260222-123456-1"}); ok {
		t.Fatal("ID prefix fallback should not resolve — require explicit task_key")
	}
}

func TestResolveStageUnknown(t *testing.T) {
	reg := NewFromSkills(testSkills())
	if _, ok := reg.ResolveStage(StageInput{ID: "42"}); ok {
		t.Fatal("unknown item should not resolve")
	}
}

func TestResolveStageByExactID(t *testing.T) {
	reg := NewFromSkills(testSkills())
	tt, ok := reg.ResolveStage(StageInput{ID: "reflect"})
	if !ok || tt.Key != "reflect" {
		t.Fatalf("resolve by exact id = %+v, %v", tt, ok)
	}
}
