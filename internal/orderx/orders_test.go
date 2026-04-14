package orderx

import (
	"testing"

	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/skill"
)

func TestIsValidStageTaskTypeAcceptsStageKindOnlySkill(t *testing.T) {
	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "land", Path: "/skills/land", Frontmatter: skill.Frontmatter{StageKind: "land"}},
	})
	if !isValidStageTaskType(&Stage{TaskKey: "land"}, reg) {
		t.Fatal("land should be a valid stage task type when its skill has stage_kind")
	}
	if isValidStageTaskType(&Stage{TaskKey: "deploy"}, reg) {
		t.Fatal("unregistered deploy should not be valid")
	}
}
