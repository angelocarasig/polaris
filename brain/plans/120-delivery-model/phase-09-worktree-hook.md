Back to [[plans/120-delivery-model/overview]]

# Phase 9 — Worktree Hook Regex

**Depends on:** 8. **Lane:** B.

## Goal
The PreToolUse hook recognises Polaris worktrees at their new location.

## Changes
- **`worktree/hook.go:20`:**
  - `reCdWorktrees` matches `\.polaris/worktrees/`
  - the deny messages at `:78,83` name `.polaris/worktrees/`
  - `cd .claude/worktrees/x` stays **allowed**: that's Claude Code's own folder, and implementation subagents use it
  - keep the write-command guard for agent sessions in the primary checkout, and the rule that blocks raw `git worktree` commands
- **`worktree/hook_test.go`:** cases for `cd .polaris/worktrees/x`, `cd .claude/worktrees/x`, raw `git worktree add`, and `git commit` in the primary checkout during an agent session.
- **`.agents/skills/worktree/SKILL.md`:** update the path text.

## Data structures
None.

## Routing
Implementation · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:** `go test ./worktree/...`.
- **Runtime:**
  - `echo '{"tool_name":"Bash","tool_input":{"command":"git worktree add x"}}' | go run . worktree hook` prints a deny
  - the same command with `cd .claude/worktrees/x && ls` is allowed
