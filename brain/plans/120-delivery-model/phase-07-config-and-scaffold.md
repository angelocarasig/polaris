Back to [[plans/120-delivery-model/overview]]

# Phase 7 — Config Path, Legacy Check and `.polaris/` Scaffold

**Depends on:** 6. **Lane:** A.

## Goal
Config lives at `.polaris/config.toml`. First run creates a self-contained `.polaris/` with its own `.gitignore`. A project still on the old layout gets a clear "run `polaris migrate`" error, except from the commands that must keep working during migration.

## Changes
- **`config/types_defaults.go:11,14`:** `DefaultConfigPath` becomes `paths.ConfigRel`. Update the user-facing text naming `.polaris.toml` in:
  - `config/parse.go:53`
  - `config/diagnostics.go:26,34,48,84,95`
  - `main.go:210`
- **`root.go`:**
  - The legacy check runs in `PersistentPreRunE`, **before** `EnsureProjectStructure` (`root.go:49-53`). Otherwise a legacy repo would get a default `.polaris/config.toml` scaffolded and never see the error.
  - It fires when `LegacyConfig` exists and `Config` doesn't.
  - It applies to `start`, `status`, `reset`, `event` and `skills`.
  - It does not apply to `version`, `migrate`, `schema` and `worktree`. `worktree hook` is the Claude Code PreToolUse hook (`.claude/settings.json`), and the `worktree` skill depends on the `worktree` subcommands.
  - Error text: "found legacy .polaris.toml; Polaris now reads .polaris/config.toml. Run `polaris migrate` to preview, then `polaris migrate --apply`."
- **`startup/firstrun.go`:**
  - scaffold `.polaris/config.toml` with `mode`, `[routing.defaults]` and **no `[skills]` section**, since the default comes from phase 10
  - scaffold `.polaris/.gitignore` containing `state/` and `worktrees/`
  - create `skills/` and `proof/flows/`
  - update the welcome text
- **Tests:** `startup/firstrun_test.go` (10 references), `startup/integration_test.go:137`, `root_test.go`.

**This repo:** it has a legacy `.polaris.toml` until phase 15. Don't run `polaris start` from code built after this phase until then. The exempt commands, including the worktree hook, keep working.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go test ./config/... ./startup/... .`, plus table tests for the legacy check: each listed command errors, and each exempt command runs.
- **Runtime:**
  - In a fresh temp git repo, `go run . start --once` creates the scaffold. `git status` shows `.polaris/config.toml` and `.polaris/.gitignore`, but not `state/`.
  - In a repo with only `.polaris.toml`, `start` prints the migrate error and `worktree list` still works.
