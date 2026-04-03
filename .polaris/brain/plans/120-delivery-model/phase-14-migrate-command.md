Back to [[plans/120-delivery-model/overview]]

# Phase 14 — `polaris migrate` Command

**Depends on:** 13. **Lane:** serial.

## Goal
A one-time command that converts an old-layout project to `.polaris/`. Running it again after success does nothing. Plain mode prints the plan; `--apply` executes it.

## Changes
- **New `internal/migrate/`:**
  - a planner: a pure function from a filesystem scan to `[]MigrationStep`
  - an executor
- **New `cmd_migrate.go`.** Register it in `cmdmeta/cmdmeta.go`, add it with `root.AddCommand` in `root.go:69`, add it to the expected list in `root_test.go:14`, and add a row plus a `requiredCommands` entry in `generate/skill_polaris.go`.
- **New `worktree.App.Move(name, dest)`:** wraps `git worktree move` and runs `git worktree repair` afterwards. Never use plain file moves for worktrees.

**Migration rules:**

| What | Rule |
|---|---|
| Config | `.polaris.toml` → `.polaris/config.toml`. Inside it, rewrite `".agents/skills"` → `".polaris/skills"`. |
| Runtime files | Every existing `.polaris/*` entry except `config.toml`, `.gitignore`, `skills`, `hooks`, `brain`, `proof`, `todos.md`, `state` and `worktrees` moves into `state/`. If `state/` already has a file with the same name, the legacy copy is deleted and listed in the output. |
| Skills and hooks | `.agents/skills` → `.polaris/skills`; `.agents/hooks` → `.polaris/hooks`. Remove `.agents/` if it ends up empty. |
| Todos | If the root `todos.md` exists, move it to `.polaris/todos.md`. Otherwise, if `brain/todos.md` exists (as in this repo), move that to `.polaris/todos.md` **before** moving `brain/`. |
| Brain | `brain/` → `.polaris/brain/`. |
| Worktrees | `.worktrees/*` → `.polaris/worktrees/*` through `worktree.App.Move`. Skip `.worktrees/.merge-lock`. Remove `.worktrees/` if it ends up empty. |
| `.gitignore` | Write `.polaris/.gitignore` with `state/` and `worktrees/`. Move any `brain/.obsidian` and `brain/vision/slides/*` root entries into it as `brain/...`. Remove exactly these root lines: `.polaris/*`, `.polaris/`, `.worktrees/`, `.worktrees`. |
| `.claude` symlinks | Re-point `skills` and `hooks` to `../.polaris/...`, only if they currently point into `.agents/`. Delete a dangling `agents` link. |
| Safety | Refuse to run if a lock is held (`lockfile.TryLock` on `.polaris/polaris.lock`, `.polaris/state/polaris.lock`, `.worktrees/.merge-lock` and `state/.merge-lock`), or if run from a linked worktree (git-dir ≠ git-common-dir). |

Migrate never edits file *contents* other than the config and `.gitignore`. Content references to old paths (skills, scripts, `CLAUDE.md`) belong to phase 15 for this repo, and are shown as warnings for other repos.

## Data structures
`MigrationStep{Kind(move|move_worktree|write|delete_line|relink|delete), From, To, Note}`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** a Go test that:
  1. builds a temp repo with `git init`, a legacy layout and `git worktree add .worktrees/x -b x`
  2. runs the planner and the executor (`--apply`) twice
  3. asserts the second plan is empty, `git worktree list --porcelain` has no `prunable` entries, and `.polaris/config.toml` isn't ignored by git

  Plus planner table tests: fresh repo, partly migrated, already migrated, lock held, `brain/todos.md`-only.
- **Runtime:** `go run . migrate` in this repo prints a plan and changes nothing (`git status` unchanged).
