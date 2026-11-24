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

const (
	roleModelSonnet = "claude-sonnet-5-5"
	roleModelHaiku  = "claude-haiku-5-5"
	roleModelOpus   = "claude-opus-5-5"
)

// builtInRoles are each role's model and effort when the config sets none.
var builtInRoles = map[string]AgentRoleConfig{
	"driver":     {Model: roleModelOpus, Effort: "medium"},
	"gatherer":   {Model: roleModelOpus, Effort: "low"},
	"teacher":    {Model: roleModelOpus, Effort: "medium"},
	"reviewer":   {Model: roleModelOpus, Effort: "medium"},
	"auditor":    {Model: roleModelOpus, Effort: "medium"},
	"profiler":   {Model: roleModelSonnet, Effort: "medium"},
	"pilot":      {Model: roleModelSonnet, Effort: "medium"},
	"tester":     {Model: roleModelSonnet, Effort: "low"},
	"student":    {Model: roleModelHaiku, Effort: "low"},
	"scribe":     {Model: roleModelHaiku, Effort: "low"},
	"chronicler": {Model: roleModelHaiku, Effort: "low"},
}

// agentEfforts are the reasoning efforts an agent may run at.
var agentEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// RoleDefaults returns the model and effort an agent of role runs on:
// [agents.roles.<role>] where set, else the role's built-in. Either is
// empty when neither has one: a role Polaris does not know needs --model,
// and effort is left to the provider.
func (a AgentsConfig) RoleDefaults(role string) (model, effort string) {
	role = strings.TrimSpace(role)
	configured, builtIn := a.Roles[role], builtInRoles[role]
	model = strings.TrimSpace(configured.Model)
	if model == "" {
		model = builtIn.Model
	}
	effort = strings.TrimSpace(configured.Effort)
	if effort == "" {
		effort = builtIn.Effort
	}
	return model, effort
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
