Back to [[plans/125-issue-refiner/overview]]

# Phase 12 — Completion gate

## Goal

No order leaves the pipeline with an `open` question, by any exit.

## Changes

- `loop/drive.go` (`unfinishedWork`): refuse `order ready` while questions are open. The error names them, e.g. "2 open questions: q2, q4; have a reviewer answer, dismiss or defer…"; a defer still counts as open.
- `internal/reducer/delivery.go`: `reduceReviewApprovedExternal` refuses approval while questions are open.
  - It records a visible blocker on the order (a `blocked_reason` the snapshot shows). It doesn't drop the event silently.
  - When the last question closes, a Merging state that is still pending is applied again.
- `internal/reducer/reducer.go` (`finishCompleted`): the same guard on the no-PR done path.

## Rules

- The gate is in code, not in skill prose ([[principles/encode-lessons-in-structure]]).
- Auto mode follows the same guard. Nothing gets past it.

## Routing

`claude` / `claude-opus-5-5` (Architecture / judgment): three exits, and the re-apply on unblock is subtle.

## Verification

**Static:** `pnpm check`.

**Runtime:**
- `order ready` is refused with one open question and succeeds once it is answered.
- Linear Merging while a question is open shows a blocker; answering it lands the order without a second Merging.
- The no-PR done path is blocked and then completes.
- An order with no questions behaves exactly as before.
