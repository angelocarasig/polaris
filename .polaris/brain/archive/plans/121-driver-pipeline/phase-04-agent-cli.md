Back to [[plans/121-driver-pipeline/overview]]

# Phase 4 — Agent Primitives (`polaris agent …`)

**Depends on:** 3.

## Goal
The driver's only way to act. Every command writes a control command or event, so the loop stays the single writer.

## Commands
All take `--order` (default `$POLARIS_ORDER_ID`) and print JSON.
- `spawn --role R --skill S --model M --effort E --brief FILE [--branch sub|order] [--id ID] [--allow-markdown]`: queues an agent.
  - `--branch sub` creates a sub-branch `<order-branch>--<id>` in its own worktree off the order branch.
  - The session gets `POLARIS_AGENT_ID`, `POLARIS_ROLE`, the brief path, `GH_REPO` and the enforcement hooks.
- `status [ID]`: agents with status, last activity, current action and report path.
- `steer ID "text"`: sends a steer message into a running agent's session, using the existing steer mechanism.
- `stop ID`.
- `watch [--min 30s --max 10m]`: blocks until any agent's status changes or one looks stalled (no activity for longer than the current interval), with exponential backoff between checks. It prints what changed. This is the driver's check-in loop.
- `merge ID`: merges an agent's sub-branch into the order branch, through worktree code. A conflict returns a structured error, so the driver can start `resolve`.
- `report --summary FILE`: an agent finishes and registers its report (sets `report_path`, emits `agent_reported`).
- `polaris proof add` records the producing agent ID (`$POLARIS_AGENT_ID`) and session ID on each proof item, so proof is matched to the agent and stage that made it, not by task key and time.

## Tests
- Command tests against a fake loop or state dir.
- `watch` backoff timing with a fake clock.
- `merge` clean and conflicting.
