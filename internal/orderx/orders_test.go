package orderx

import (
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/skill"
)

func TestValidateOrderStatusAcceptsDeliveryStatuses(t *testing.T) {
	for _, status := range []OrderStatus{OrderStatusInReview, OrderStatusLanding} {
		if err := ValidateOrderStatus(status); err != nil {
			t.Errorf("ValidateOrderStatus(%q) = %v, want nil", status, err)
		}
	}
}

// Incoming orders start fresh, so a delivery status from the scheduler is
// rejected like a terminal one.
// TestUnresolvedStagesListsWhatNormalizationDrops names each incoming
// stage no skill runs, which normalization drops, and whether its order
// goes with it: ALE-10's only stage, drive, takes the order; a review
// stage whose skill is missing beside a stage that resolves takes only
// itself. The schedule order's own stage always stays.
func TestUnresolvedStagesListsWhatNormalizationDrops(t *testing.T) {
	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{StageKind: "work"}},
	})
	of := OrdersFile{Orders: []Order{
		{ID: "ALE-10", Stages: []Stage{{TaskKey: "drive", Skill: "drive"}}},
		{ID: "ALE-11", Stages: []Stage{{TaskKey: "execute"}, {TaskKey: "review-code"}}},
		{ID: "schedule", Stages: []Stage{{TaskKey: "schedule"}}},
	}}
	got := UnresolvedStages(of, reg)
	want := []UnresolvedStage{
		{OrderID: "ALE-10", Index: 0, TaskKey: "drive", Skill: "drive", OrderDropped: true},
		{OrderID: "ALE-11", Index: 1, TaskKey: "review-code"},
	}
	if len(got) != len(want) {
		t.Fatalf("UnresolvedStages = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("UnresolvedStages[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got[0].MissingSkill() != "drive" || got[1].MissingSkill() != "review-code" {
		t.Errorf("missing skills = %q, %q; want drive, review-code", got[0].MissingSkill(), got[1].MissingSkill())
	}
}

func TestNormalizeAndValidateOrdersRejectsDeliveryStatus(t *testing.T) {
	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{StageKind: "work"}},
	})
	for _, status := range []OrderStatus{OrderStatusInReview, OrderStatusLanding} {
		t.Run(string(status), func(t *testing.T) {
			input := OrdersFile{Orders: []Order{{
				ID:     "review-1",
				Status: status,
				Stages: []Stage{{TaskKey: "execute", Skill: "execute", Status: StageStatusPending}},
			}}}
			_, _, err := NormalizeAndValidateOrders(input, reg, config.DefaultConfig())
			if err == nil || !strings.Contains(err.Error(), "delivery status") {
				t.Fatalf("err = %v, want delivery status rejection", err)
			}
		})
	}
}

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
