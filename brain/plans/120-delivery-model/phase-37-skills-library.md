Back to [[plans/120-delivery-model/overview]]

# Phase 37 — Shared Skills Library and `polaris skills install`

**Depends on:** 10, 15, 22, 28. It runs after 28 because both edit `cmdmeta` and `generate/skill_polaris.go`. **Lane:** F (37, then 38–42).

## Goal
Generic delivery skills are version-controlled in this repo under `library/skills/` and linked into `~/.polaris/skills`, so every project gets them. Project-specific skills stay in `.polaris/skills/`, and a project skill with the same name overrides a library one.

## Changes
- **New `library/skills/`:** `git mv` `schedule`, `plan`, `execute`, `quality` and `reflect`, with their `references/` and `scripts/`, from `.polaris/skills/` into it. Add `stage_kind` to each:
  - `execute`, `plan`, `reflect` → `work`
  - `quality` → `proof`, so it runs again after rework

  This repo's project-specific skills (`go-best-practices`, `react-best-practices`, `ts-best-practices`, `testing`, `brain`, `todo`, `refine`, `worktree`, `commit` and others) stay in `.polaris/skills/`.
- **New `cmd_skills.go` subcommand `polaris skills install [--from <dir>]`:**
  - `--from` defaults to `<projectDir>/library/skills`
  - creates `~/.polaris/skills/<name>` as **absolute symlinks**
  - running it again changes nothing
  - errors if a real folder (not a symlink) with the same name exists
  - prints what it linked
  - register it in `cmdmeta` under `skills`, add a row in `generate/skill_polaris.go`, and update `root_test.go:157`
- **New `library/skills/skills_test.go`** (package `skills_test`): holds the script golden tests for phases 38–39. Because `library/` isn't a dot-folder, `go test ./...` picks it up.
- **`.claude/skills`:** stays pointed at `.polaris/skills`. Interactive Claude sessions in this repo see the library skills through `~/.claude/skills` only if you link them there too. The handover document covers that.

Use the `skill-creator` skill when editing skill frontmatter.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - with `HOME=t.TempDir()`: install creates links, a second run does nothing, and a real-folder conflict errors
  - `go run . skills list` resolves `schedule` from `~/.polaris/skills` → `library/skills/schedule`
  - `pnpm generate` shows no diff
- **Runtime:** run `go run . skills install`, then `go run . start --once` (loop paused afterwards). `mise.json` `task_types` still lists schedule, execute, plan, quality, reflect, meditate and oops.
