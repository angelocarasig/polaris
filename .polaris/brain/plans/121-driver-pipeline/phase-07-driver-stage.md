Back to [[plans/121-driver-pipeline/overview]]

# Phase 7 — The Driver Replaces the Fixed Pipeline

**Depends on:** 4, 5, 6.

## Goal
A promoted ticket gets exactly one stage, `drive`. The driver session runs the pipeline in the overview through `polaris agent`, and finishes with `polaris order ready`.

## Changes
- **The `schedule` skill and order promotion:** a tracker ticket becomes an order with the single stage `drive` (Opus, high). Remove the fixed stage list and the `execute`, `verify-ios`, `test-proof`, `quality`, `plan` and `revise` stage skills. Their reusable scripts move to the new skills in phases 8–13.
- **`drive` skill** (adapt pstack's `swarm` and `poteto-mode` playbooks):
  - The pipeline order, the role and model table, and the caps.
  - Writing `plan.md` after review-design: work units (at most 3), acceptance criteria per unit, which testers to run.
  - The `watch` check-in loop, and unblocking agents (steer, re-brief, stop and respawn).
  - Merging sub-branches and starting `resolve` on conflict.
  - Fix rounds: findings go back to a tutor and learn pair.
  - Escalating "it would be a larger change" instead of accepting a patch.
  - The user's steers outrank `plan.md`; record each one in `log.md`.
  - Docs, then chronicle, then `polaris order ready`.
- **`polaris order ready`:** completes the drive stage, so the existing delivery flow publishes the PR and moves Linear to In Review.
- **Rework:** the driver session restarts with a resume brief: the review comments become requirements, entering at step 3.
- **Steering:** the steer control targets the driver by default.
- **The `land` and `resolve` skills** stay, with their prompts updated for the new layout.

## Tests
- Promotion makes one drive stage.
- `order ready` leads to publish.
- Rework re-enters the driver.
- Steer reaches the driver.
- The deleted skills are gone from the registry, and the skills contract tests are updated.
