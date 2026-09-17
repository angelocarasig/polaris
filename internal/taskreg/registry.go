package taskreg

import (
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/skill"
)

// TaskType is one registered task kind, discovered from skill frontmatter.
type TaskType struct {
	Key       string // skill name (e.g., "schedule", "execute", "deploy")
	Schedule  string // one-line guidance for schedule skill
	SkillPath string // absolute path to skill directory
	// StageKind is the skill's delivery role; empty means state.StageKindWork.
	StageKind state.StageKind
	// Schedulable reports that the scheduler may schedule this type (the
	// skill has schedule frontmatter). Unschedulable types are stages only
	// the reducer adds, such as revise, land and resolve.
	Schedulable bool
}

// StageInput contains stage fields needed for task resolution.
type StageInput struct {
	ID      string
	TaskKey string
	Skill   string
}

// Registry indexes task types for fast lookup by key, and every skill's
// folder, for the agents that run skills which are no stage.
type Registry struct {
	types []TaskType
	byKey map[string]TaskType
	paths map[string]string
}

// NewFromSkills builds a registry from discovered skill metadata. Only
// skills with schedule frontmatter or a stage_kind are task types; every
// skill's folder is kept for SkillPath.
func NewFromSkills(skills []skill.SkillMeta) Registry {
	types := make([]TaskType, 0, len(skills))
	paths := make(map[string]string, len(skills))
	for _, s := range skills {
		if key := normalize(s.Name); key != "" {
			paths[key] = s.Path
		}
		if !s.Frontmatter.IsRegistered() {
			continue
		}
		types = append(types, TaskType{
			Key:         s.Name,
			Schedule:    s.Frontmatter.Schedule,
			SkillPath:   s.Path,
			StageKind:   state.StageKind(s.Frontmatter.StageKind),
			Schedulable: s.Frontmatter.IsTaskType(),
		})
	}
	reg := Registry{
		types: types,
		byKey: make(map[string]TaskType, len(types)),
		paths: paths,
	}
	for _, tt := range types {
		key := normalize(tt.Key)
		if key != "" {
			reg.byKey[key] = tt
		}
	}
	return reg
}

// SkillPath returns the folder of the discovered skill named, task type or
// not: the skill an agent runs.
func (r Registry) SkillPath(name string) (string, bool) {
	path, ok := r.paths[normalize(name)]
	return path, ok
}

func (r Registry) All() []TaskType {
	out := make([]TaskType, len(r.types))
	copy(out, r.types)
	return out
}

// Schedulable returns the task types the scheduler may schedule, in
// registration order.
func (r Registry) Schedulable() []TaskType {
	out := make([]TaskType, 0, len(r.types))
	for _, tt := range r.types {
		if tt.Schedulable {
			out = append(out, tt)
		}
	}
	return out
}

func (r Registry) ByKey(taskKey string) (TaskType, bool) {
	tt, ok := r.byKey[normalize(taskKey)]
	return tt, ok
}

// ResolveStage resolves a stage to its task type.
// Resolution order: task_key → skill name → exact id match.
func (r Registry) ResolveStage(item StageInput) (TaskType, bool) {
	if taskKey := normalize(item.TaskKey); taskKey != "" {
		if tt, ok := r.byKey[taskKey]; ok {
			return tt, true
		}
		return TaskType{}, false
	}

	if sk := normalize(item.Skill); sk != "" {
		if tt, ok := r.byKey[sk]; ok {
			return tt, true
		}
		return TaskType{}, false
	}

	id := normalize(item.ID)
	if id == "" {
		return TaskType{}, false
	}
	if tt, ok := r.byKey[id]; ok {
		return tt, true
	}
	return TaskType{}, false
}

func normalize(value string) string {
	return stringx.Normalize(value)
}
