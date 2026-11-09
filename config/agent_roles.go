package config

import (
	"fmt"
	"sort"
	"strings"
)

// AgentRoleConfig is one [agents.roles.<role>] table: what an order's role
// agent runs on when `polaris agent spawn` names no --model or --effort.
type AgentRoleConfig struct {
	Model  string `toml:"model"`
	Effort string `toml:"effort"`
}

// Agent model defaults, by what a role does: read-only mapping and
// recording on Sonnet, the student who types the teacher's instructions on
// Haiku, and judgement (driving, teaching, reviewing, auditing,
// profiling) on Opus.
const (
	roleModelSonnet = "claude-sonnet-5-5"
	roleModelHaiku  = "claude-haiku-5-5"
	roleModelOpus   = "claude-opus-5-5"
)

// builtInRoleModels are the role models used when the config sets none.
var builtInRoleModels = map[string]string{
	"gatherer":   roleModelSonnet,
	"scribe":     roleModelSonnet,
	"chronicler": roleModelSonnet,
	"tester":     roleModelSonnet,
	"pilot":      roleModelSonnet,
	"student":    roleModelHaiku,
	"driver":     roleModelOpus,
	"teacher":    roleModelOpus,
	"reviewer":   roleModelOpus,
	"auditor":    roleModelOpus,
	"profiler":   roleModelOpus,
}

// agentEfforts are the reasoning efforts an agent may run at.
var agentEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// RoleDefaults returns the model and effort an agent of role runs on when
// its spawn names none: [agents.roles.<role>] where set, else the built-in
// model for the role. Either is empty when neither has one: a role Polaris
// does not know needs --model, and effort is left to the provider.
func (a AgentsConfig) RoleDefaults(role string) (model, effort string) {
	role = strings.TrimSpace(role)
	configured := a.Roles[role]
	model = strings.TrimSpace(configured.Model)
	if model == "" {
		model = builtInRoleModels[role]
	}
	return model, strings.TrimSpace(configured.Effort)
}

// normalizeAgentRoles trims [agents.roles] values and drops an effort that
// is none of agentEfforts, with a diagnostic: the provider would refuse it
// at spawn.
func normalizeAgentRoles(agents *AgentsConfig, diagnostics *[]ConfigDiagnostic) {
	roles := make([]string, 0, len(agents.Roles))
	for role := range agents.Roles {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		rc := agents.Roles[role]
		rc.Model = strings.TrimSpace(rc.Model)
		rc.Effort = strings.ToLower(strings.TrimSpace(rc.Effort))
		if rc.Effort != "" && !isAgentEffort(rc.Effort) {
			appendNormalizedValueDiagnostic(diagnostics, "agents.roles."+role+".effort",
				fmt.Sprintf("effort %q unsupported (valid: %s); using the provider's default", rc.Effort, strings.Join(agentEfforts, ", ")),
			)
			rc.Effort = ""
		}
		agents.Roles[role] = rc
	}
}

func isAgentEffort(effort string) bool {
	for _, e := range agentEfforts {
		if e == effort {
			return true
		}
	}
	return false
}
