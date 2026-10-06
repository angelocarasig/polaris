package loop

import (
	"strings"

	"github.com/angelocarasig/polaris/internal/stringx"
)

const bootstrapSessionPrefix = "bootstrap-"

const bootstrapPrompt = `# Bootstrap: Create Schedule Skill

You are a bootstrap agent. Your only job is to create a schedule skill for this Polaris project, then exit.

Use Skill(skill-creator) to help write the skill file.

## Steps

1. Check if the file ` + "`.polaris/skills/schedule/SKILL.md`" + ` already exists. If it does, exit immediately — nothing to do.

2. Inspect the project to understand its shape:
   - Read ` + "`todos.md`" + ` if it exists (backlog items)
   - Read conversation history from {{history_dirs}} to understand what the project does
   - Read ` + "`.polaris/config.toml`" + ` for project configuration
   - Skim the top-level directory structure

3. Create ` + "`.polaris/skills/schedule/SKILL.md`" + ` with appropriate content. Use the example below as a starting template, but customize the scheduling rules and scheduling criteria to match this specific project's backlog shape and conventions you discovered.

4. Run ` + "`git add .polaris/skills/schedule/SKILL.md`" + ` and commit with message ` + "`feat: bootstrap schedule skill`" + `.

5. Exit immediately. Do NOT perform scheduling — that happens in the next cycle.

## Example Schedule Skill

` + "```" + `markdown
---
name: schedule
description: Work order scheduler. Reads .polaris/state/mise.json, writes .polaris/state/orders-next.json.
schedule: "When no active orders exist, after backlog changes, or when session history suggests re-evaluation"
---

# Schedule

Read ` + "`.polaris/state/mise.json`" + `, write ` + "`.polaris/state/orders-next.json`" + `.
The loop atomically promotes orders-next.json into orders.json — never write orders.json directly.
Use ` + "`polaris schema mise`" + ` and ` + "`polaris schema orders`" + ` as the schema source of truth.

Operate fully autonomously. Only ask the user when backlog is empty and there is no actionable work; ask them to add items to .polaris/todos.md.

## Orders

One tracker issue = one order = one branch = one PR. Every order has one stage, ` + "`" + `{"do": "drive", "runtime": "process"}` + "`" + `: Polaris starts a driver for it that runs the whole pipeline. Decide which backlog issues get orders and in what order, never how they are built.
The order id is the issue id, exactly. Skip blocked issues and those in review.
Never schedule ` + "`land` or `resolve`" + `: Polaris adds them itself.
` + "```" + `

## Constraints

- Do NOT modify any existing files except to create the new skill
- Do NOT run ` + "`polaris`" + ` commands
- Do NOT perform scheduling — just create the skill file
- Keep the skill concise but complete enough to schedule work effectively`

// buildBootstrapPrompt returns the bootstrap prompt with {{history_dirs}}
// substituted based on provider.
func buildBootstrapPrompt(provider string) string {
	provider = stringx.Normalize(provider)
	var historyDirs string
	switch provider {
	case "codex":
		historyDirs = "`.codex/` (and `.claude/` if it exists)"
	case "claude":
		historyDirs = "`.claude/` (and `.codex/` if it exists)"
	default:
		historyDirs = "`.claude/` and/or `.codex/` if they exist"
	}

	return strings.ReplaceAll(bootstrapPrompt, "{{history_dirs}}", historyDirs)
}

func isBootstrapSession(name string) bool {
	return strings.HasPrefix(name, bootstrapSessionPrefix)
}
