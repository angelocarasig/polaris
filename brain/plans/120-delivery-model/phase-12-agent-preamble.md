Back to [[plans/120-delivery-model/overview]]

# Phase 12 — Agent Preamble for the New Layout

**Depends on:** 4. **Lane:** any time after 4.

## Goal
The fixed preamble every agent gets describes the new layout correctly.

Once worktrees contain a tracked `.polaris/` (config, skills, brain, todos) but not `state/`, the current line "the .polaris/ directory is in the main checkout, not in your worktree" becomes wrong.

Hook script moves and `.claude/settings.json` changes are **not** in this phase. Changing them before this repo's brain moves would break the hooks, so they're in phase 15.

## Changes
- **`dispatcher/preamble.go`:**
  - todos → `.polaris/todos.md`
  - learnings → `.polaris/brain/`
  - "Your worktree contains the tracked `.polaris/` files (config, skills, brain). Runtime state (`.polaris/state/`) lives only in the main checkout. Don't read it; your task context is in this prompt."
  - "Register proof with `polaris proof add` (see your skill)." This applies once phase 28 lands; it's harmless before.
- **`dispatcher/preamble_test.go:14-15`:** update the assertions.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:** `go test ./dispatcher/...`.
- **Runtime:** the preamble printed by a dispatcher test (or a dispatched session's `prompt.txt`) contains the new text.
