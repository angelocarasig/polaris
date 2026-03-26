Back to [[plans/120-delivery-model/overview]]

# Phase 27 — Agent Session Environment

**Depends on:** 15. **Lane:** D, can run in parallel with C1–C3.

## Goal
An agent running in a worktree can call `polaris` and reach the **main project's** state and its own order. It can also find its skill's folder, for `scripts/`.

**Verified:**
- The dispatcher sets only `POLARIS_WORKTREE`, `POLARIS_PROVIDER`, `POLARIS_MODEL` and `POLARIS_REASONING_LEVEL` (`dispatcher/command.go:103-107`).
- `POLARIS_SESSION_ID` is added only by the process runtime (`process_dispatcher.go:173`).
- `DispatchRequest.EnvVars` exists, but nothing fills it (`loop/cook_spawn.go:83-95`).
- `resolveProjectDir` falls back to the working directory (`root.go:84-95`). That's the worktree for an agent, so the existing `polaris event emit --session $POLARIS_SESSION_ID` calls in skills already write into the wrong `.polaris/`.
- `loadSkillBundle` inlines only `SKILL.md` and `references/`, never the skill's path (`dispatcher/skill_bundle.go:40-75`).

## Changes
- **`loop/cook_spawn.go`:** fill `req.EnvVars` with:
  - `POLARIS_PROJECT_DIR` (the main checkout)
  - `POLARIS_ORDER_ID`, `POLARIS_STAGE_INDEX`, `POLARIS_TASK_KEY`
  - `POLARIS_SKILL_DIR` (the resolved skill folder)
- **`root.go`:** `resolveProjectDir` honours `POLARIS_PROJECT_DIR` first, before any flag and before the working directory. `PersistentPreRunE` stores the caller's original working directory on `App` before it runs `chdir`, so commands can resolve relative file arguments (phase 28 needs this).
- **`dispatcher/skill_bundle.go`:** add `Skill directory: <absolute path>` to the bundle header, under `# Skill: <name>`.

## Data structures
`App.CallerWD string`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - a dispatcher test asserts the env vars are present in the built command environment
  - a root test: with `POLARIS_PROJECT_DIR=/x` and the working directory in a worktree, `App.RuntimeDir()` is `/x/.polaris/state`
  - a skill bundle test checks the header
- **Runtime:** dispatch a test stage whose prompt runs `env | grep POLARIS_` and `polaris event emit stage_message --payload '{"message":"hi"}'`. The event appears in the **main** project's `state/`, not the worktree's.
