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
