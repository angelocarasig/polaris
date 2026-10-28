Back to [[plans/121-driver-pipeline/overview]]

# Phase 6 — Handover Documents and Goals

**Depends on:** 4.

## Goal
Every agent works from a written brief to a goal, and hands back a written report.

## Changes
- **Layout:** `.polaris/state/orders/<id>/`:
  - `plan.md` (driver)
  - `agents/<agent-id>/brief.md`
  - `agents/<agent-id>/report.md`
  - `log.md`: the driver's decision log, append-only
- **The brief template** (written by the spawner) holds: goal, success criteria, inputs (paths to earlier reports), constraints, the files or areas in scope, and the report format.
- **Goal spike, first:** check whether Claude Code's goal feature ("keep working until the goal is met") works in `claude --output-format stream-json` sessions, and how it's set (flag, settings or prompt). Record the result in a brain note.
  - **If it works:** each agent session starts with its goal set from `brief.md`.
  - **If not:** Polaris's equivalent. The preamble states the goal and criteria. The session counts as done only when it ran `polaris agent report`. A session that exits without reporting is resumed (`--resume`) with "goal not met yet: <criteria>", up to 3 times, then marked failed for the driver.
- **Snapshot and UI data:** the handover file list per order.

## Tests
- Brief rendering.
- The report-required completion rule.
- Resume on exit without a report.
