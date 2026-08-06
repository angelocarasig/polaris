Back to [[plans/121-driver-pipeline/overview]]

# Phase 1 — Truthful Issue Page

**Depends on:** none.

## Goal
The issue page shows what actually ran.

## Defects to fix (seen on ALE-9)
- **"Latest agent: No agent has run on this issue yet"** shows although 8 stages ran and their sessions exist. Find why the latest-agent lookup misses the order's sessions (session-to-order linking, or the stage's `session_id` being null in canonical state) and fix the source, not the view.
- **A failed stage and its retry show with equal weight.** A superseded attempt (failed, then re-run) collapses into the retry's history. The workpad shows one row per *current* stage, with "1 earlier attempt failed: …" expandable.
- **A stage marked completed that never ran** (no session, no proof) must not show "Done". Show it as "skipped" or "superseded", from state rather than guessed in the UI.
- Stage durations and proof chips come from real session or proof data only.

## Tests
- Reducer and snapshot tests for the session link.
- UI tests for the collapsed history and for a never-ran stage.
- Fixture: the ALE-9 stage shape (failed, phantom completed, re-run).
