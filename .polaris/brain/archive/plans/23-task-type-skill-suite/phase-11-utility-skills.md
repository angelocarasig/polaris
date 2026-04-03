Back to [[archive/plans/23-task-type-skill-suite/overview]]

# Phase 11: Utility Skills — Debugging + Plan Skill Update

## Goal

Light amendments to the debugging utility skill, and update the plan skill for native commands. Neither is a task type — no `polaris:` frontmatter.

## Debugging

### Current State

- `.agents/skills/debugging/SKILL.md` — well-structured root-cause methodology, already principle-grounded. Missing Polaris-specific repair context.

### Changes

- Rewrite `.agents/skills/debugging/SKILL.md` — **use the `skill-creator` skill**
- Add Polaris-specific repair context: common failure modes (missing skills, stale queue, config errors, tmux issues)
- Add `.polaris/` state file inspection as diagnostic step
- Add brain-update step: capture novel gotchas
- Keep existing root-cause methodology — it's well-written
- No `polaris:` frontmatter — this is a utility skill invoked by oops (infrastructure fixes) and execute (diagnostic steps)

### Principles

- [[principles/prove-it-works]] — for repair: check `.polaris/` state files directly
- [[principles/never-block-on-the-human]] — repair sessions must be fully autonomous

## Plan Skill

### Current State

- `.agents/skills/plan/SKILL.md` — references stale `go -C polaris run .` commands

### Changes

- Update `.agents/skills/plan/SKILL.md` — **use the `skill-creator` skill**
- Replace `go -C polaris run . plan create/phase` with native `polaris plan create/phase-add`
- Replace `go -C polaris run . todo add/edit` with configured backlog adapter commands
- Add Routing section to phase file template (provider/model/rationale)
- Add routing guidance table:

| Phase type | Provider | Model | When |
|------------|----------|-------|------|
| Implementation | `codex` | `gpt-5.4` | Coding against a clear spec |
| Architecture / judgment | `claude` | `claude-opus-5-5` | Design decisions, complex refactoring |
| Skill creation | `claude` | `claude-opus-5-5` | Writing skills, brain notes |
| Scaffolding | `codex` | `gpt-5.4` | Boilerplate, mechanical transforms |

- Update backlog item link-back via configured adapter after plan creation
- No `polaris:` frontmatter — planning is user-invoked, not Polaris-scheduled

## Verification

- Static: Debugging SKILL.md has Polaris repair context, `.polaris/` diagnostic step
- Static: Plan skill uses `polaris plan create/phase-add` (native commands)
- Static: Plan skill uses backlog adapter for todo operations
- Static: Phase file template includes Routing section
- No references to `go -C polaris run . plan` or `go -C polaris run . todo`
- Spawn a plan session: verify phase files include Routing sections
