Back to [[plans/125-issue-refiner/overview]]

# Phase 1 — Read-only dispatch mode

## Goal

Let the loop dispatch a session that can read the project but can write only one named file. Today every session runs with `bypassPermissions` and no tool restriction, so "read-only" exists only if a prompt asks for it.

## Changes

- `dispatcher/types.go`: add a `ReadOnly` option to `DispatchRequest`. It carries the single path the session may write.
- `dispatcher/command.go`:
  - When `ReadOnly` is set, `claudeBaseArgs` limits the tools to read, search and Write.
  - Codex routing for a read-only request is refused with a clear error ([[codebase/provider-routing-must-fail-loudly]]).
- `dispatcher/enforce_settings.go`: for read-only requests, add a PreToolUse rule that rejects any Write outside the allowed path.

## Data structures

- `ReadOnly` on `DispatchRequest`: either nothing (normal session) or the one writable path. There is no separate boolean.

## Routing

`claude` / `claude-opus-5-5` (Implementation)

## Verification

**Static:** `pnpm check`.

**Runtime:**
- Unit tests:
  - the argument list for a read-only Claude request
  - Codex is refused
  - the enforce settings include the path rule
- Check the hook for real:
  - Spawn a read-only `claude -p` session that tries to write a file outside the allowed path. The write is blocked.
  - A write to the allowed path succeeds.
- Watch for the `--tools` positional-argument trap ([[codebase/claude-print-flag-gotchas]]).
