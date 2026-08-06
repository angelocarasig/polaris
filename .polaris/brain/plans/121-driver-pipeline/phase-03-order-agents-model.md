Back to [[plans/121-driver-pipeline/overview]]

# Phase 3 — Order Agents in Canonical State

**Depends on:** none.

## Goal
An order has one **driver** session and up to 6 child **agents**. The reducer owns them, and the snapshot exposes them.

## Changes
- **State:** `Order.Driver {session_id, status}` and `Order.Agents[] {id, role, skill, model, effort, status (queued|running|blocked|done|failed|stopped), session_id, worktree, branch, brief_path, report_path, goal, started_at, last_activity, attempts}`.
- **Events:** `agent_requested`, `agent_started`, `agent_reported`, `agent_finished`, `agent_failed`, `agent_stopped`, `agent_steered`.
- **Reducer:**
  - Reject a request past 6 live agents per order. The error says the cap was reached and names the running agents.
  - Ticket cap: `max_concurrency` now counts drivers, default 3.
  - Agents are idempotent by id.
- **Snapshot and generated TS types:** expose the driver and agents per order.
- **Ledger:** each agent stage writes the effects it needs (worktree create, session spawn) through the existing effect executor.

## Tests
- Reducer table tests: caps, idempotency, every status transition.
- Snapshot projection.
- The fixture hash updated.
