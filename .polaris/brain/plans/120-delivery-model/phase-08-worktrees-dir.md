Back to [[plans/120-delivery-model/overview]]

# Phase 8 — Worktrees Dir (All Callers)

**Depends on:** 4. **Lane:** B (8 → 9). Rebase against Lane A, since both touch loop tests.

## Goal
Worktrees live in `.polaris/worktrees/`. The merge lock lives in `state/`. Git ignores worktrees through `.polaris/.gitignore`, and the root `.gitignore` is never auto-edited.

## Changes
- **`worktree/app.go`:**
  - `WorktreePath` (`:61`) and the `polarisRoot` classification (`:253`) use `Layout.Worktrees`.
  - Prune, cleanup and list (`managedWorktreeNames`, `resolveWorktreePath`, `:307-329`) recognise only paths that pass `Layout.InWorktrees`.
- **`worktree/lock.go:15`:** use `Layout.MergeLock`.
- **`worktree/commands.go:24-30`:** replace "check-ignore `.worktrees`, then append to the root `.gitignore`" with "make sure `.polaris/.gitignore` contains `worktrees/`".
- **Duplicate path builders:** `main.go:284` and `loop/cook_spawn.go:251` call `worktree.WorktreePath`, so the loop never dispatches into the old `.worktrees/`.
- **Exclusion rules for the new location:**
  - `internal/testutil/fixturedir/sync.go:28` skips a path whose relative form ends in `.polaris/worktrees`, so `fixtures:hash` never walks into live worktrees
  - `.air.toml:15` and `.air.verbose.toml:18` add `.polaris/worktrees` to `exclude_dir`
  - `scripts/repo-size-charts.go:148`
- **Tests:** `worktree/worktree_test.go` (13 references).

## Data structures
None.

## Routing
Implementation · `claude` · `claude-opus-5-5`. Use the `worktree` skill for any manual git steps; raw `git worktree` commands are blocked by the hook.

## Verification
- **Static:** `go test ./worktree/... ./loop/... . && pnpm run fixtures:hash`. The existing prune and patch-equivalence tests pass with the new root.
- **Runtime:** in a temp repo, create, list, prune and clean up a worktree through `go run . worktree ...`. The root `.gitignore` is untouched, and `git status` is clean while the worktree exists.
