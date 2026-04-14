package loop

import (
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
)

// TaskType is the canonical registry entry for a Polaris task/session type.
type TaskType = taskreg.TaskType

// ScheduleTaskKey returns the canonical steer target for the scheduler.
func ScheduleTaskKey() string {
	return "schedule"
}

// RepairTaskSkill returns the skill name for runtime repair sessions.
func RepairTaskSkill() string {
	return "debugging"
}

// registryToTaskTypeSummaries lists the schedulable task types for mise.json.
// Unschedulable types (revise, land, resolve) are left out, so the scheduler
// never sees them.
func registryToTaskTypeSummaries(reg taskreg.Registry) []mise.TaskTypeSummary {
	all := reg.Schedulable()
	summaries := make([]mise.TaskTypeSummary, len(all))
	for i, tt := range all {
		summaries[i] = mise.TaskTypeSummary{
			Key:      tt.Key,
			Schedule: tt.Schedule,
		}
	}
	return summaries
}
