package loop

import (
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/skill"
)

func testLoopRegistry() taskreg.Registry {
	return taskreg.NewFromSkills([]skill.SkillMeta{
		{
			Name:        "schedule",
			Path:        "/skills/schedule",
			Frontmatter: skill.Frontmatter{Schedule: "When queue is empty"},
		},
		{
			Name:        "execute",
			Path:        "/skills/execute",
			Frontmatter: skill.Frontmatter{Schedule: "When a planned item is ready"},
		},
		{
			Name:        "drive",
			Path:        "/skills/drive",
			Frontmatter: skill.Frontmatter{StageKind: "drive"},
		},
		{
			Name:        "reflect",
			Path:        "/skills/reflect",
			Frontmatter: skill.Frontmatter{Schedule: "After cook completes"},
		},
		{
			Name:        "meditate",
			Path:        "/skills/meditate",
			Frontmatter: skill.Frontmatter{Schedule: "Periodically after reflects"},
		},
		{
			Name:        "oops",
			Path:        "/skills/oops",
			Frontmatter: skill.Frontmatter{Schedule: "On runtime error"},
		},
		{
			Name:        "review",
			Path:        "/skills/review",
			Frontmatter: skill.Frontmatter{Schedule: "When review is needed"},
		},
		// Role skills: agents run them; the scheduler never sees them.
		{Name: "tutor", Path: "/skills/tutor"},
		{Name: "learn", Path: "/skills/learn"},
	})
}

func TestResolveByExplicitTaskKey(t *testing.T) {
	reg := testLoopRegistry()
	tt, ok := reg.ResolveStage(taskreg.StageInput{
		ID:      "x-1",
		TaskKey: "meditate",
	})
	if !ok {
		t.Fatal("expected explicit task key resolution")
	}
	if tt.Key != "meditate" {
		t.Fatalf("task key = %q, want meditate", tt.Key)
	}
}

func TestResolveByIDPrefixNoLongerMatches(t *testing.T) {
	reg := testLoopRegistry()
	if _, ok := reg.ResolveStage(taskreg.StageInput{
		ID: "schedule-20260222-123456",
	}); ok {
		t.Fatal("ID prefix fallback should not resolve — require explicit task_key")
	}
}

func TestTaskTypeSummariesLeaveOutUnschedulableTypes(t *testing.T) {
	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "When ready"}},
		{Name: "land", Path: "/skills/land", Frontmatter: skill.Frontmatter{StageKind: "land"}},
	})

	summaries := registryToTaskTypeSummaries(reg)
	if len(summaries) != 1 || summaries[0].Key != "execute" {
		t.Fatalf("summaries = %+v, want only execute", summaries)
	}
	if prompt := buildOrderTaskTypesPrompt(reg.Schedulable()); strings.Contains(prompt, "land") {
		t.Fatalf("schedule prompt lists unschedulable land:\n%s", prompt)
	}
}

func TestUnknownItemDoesNotResolve(t *testing.T) {
	reg := testLoopRegistry()
	if _, ok := reg.ResolveStage(taskreg.StageInput{
		ID: "42",
	}); ok {
		t.Fatal("unknown item should not resolve")
	}
}
