Back to [[plans/120-delivery-model/overview]]

# Phase 10 — Default Skills Path

**Depends on:** 7. **Lane:** A.

## Goal
The default skill search order is project skills, then the shared `~/.polaris/skills`.

## Changes
- **`config/types_defaults.go:214`:** `defaultSkillPaths()` returns `[]string{paths.SkillsRel, "~/.polaris/skills"}`. A missing shared folder is skipped (`skill/resolver.go` `Resolve`/`List` already continue on `ErrNotExist`); prove that with a test.
- **`loop/builtin_bootstrap.go:19,27,29`:** the bootstrap prompt creates and `git add`s `.polaris/skills/schedule/SKILL.md`.
- **`loop/schedule.go:123,225,228`:** change the `.agents/skills` text to `.polaris/skills`. Lines 18–19 are URLs to this repo on GitHub, so leave them.

This repo's `.polaris.toml` sets `paths = [".agents/skills"]` explicitly, so this phase changes nothing here until phase 15 rewrites the config.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:** `go test ./config/... ./loop/... ./skill/...`, plus a resolver test where a project skill overrides a shared skill with the same name, using `HOME=t.TempDir()`.
- **Runtime:** in a temp repo with both folders, `go run . skills list` shows each skill once, with the right source folder.
