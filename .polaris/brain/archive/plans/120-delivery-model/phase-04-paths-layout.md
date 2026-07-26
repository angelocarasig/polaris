Back to [[plans/120-delivery-model/overview]]

# Phase 4 — `internal/paths.Layout`

**Depends on:** nothing. **Lane:** 3, can run in parallel with 1–3.

## Goal
Create one place that knows every Polaris path. Today the runtime dir is built in 7 places, the worktrees dir in 5, the config path in 3, the skills default in 3 and the todos path in 10. Every later Milestone 2 phase routes through this type.

## Changes
- **New `internal/paths/layout.go` and `layout_test.go`:**
  - `paths.New(root string) Layout` does only `filepath.Abs` and `filepath.Clean`, with no other file I/O.
  - Absolute fields:

    | Field | Path |
    |---|---|
    | `Root` | `<root>/.polaris` |
    | `Config` | `.polaris/config.toml` |
    | `GitignoreFile` | `.polaris/.gitignore` |
    | `State` | `.polaris/state` |
    | `Worktrees` | `.polaris/worktrees` |
    | `Skills` | `.polaris/skills` |
    | `Hooks` | `.polaris/hooks` |
    | `Brain` | `.polaris/brain` |
    | `Todos` | `.polaris/todos.md` |
    | `ProofFlows` | `.polaris/proof/flows` |
    | `MergeLock` | `.polaris/state/.merge-lock` |
    | `LegacyConfig` | `<root>/.polaris.toml` |

  - Relative constants for config defaults, which can't hold absolute paths: `ConfigRel = ".polaris/config.toml"`, `SkillsRel = ".polaris/skills"`.
  - `ProofState(order string) (string, error)` returns `state/proof/<order>` and rejects empty IDs, path separators and `..`.
  - `InWorktrees(p string) bool` resolves symlinks on both sides, the same way `worktree/app.go:347` `canonicalPath` does. That matters for macOS `/var` vs `/private/var`.

## Data structures
`Layout`, a value type of absolute paths.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go test ./internal/paths/`. Tests cover:
  - every derived path
  - `ProofState` rejecting `""`, `a/b` and `..`
  - `InWorktrees` true and false, through a symlinked temp dir (`t.TempDir()` on macOS sits under a symlinked `/var`)
- **Runtime:** none. No callers exist until phase 5.
