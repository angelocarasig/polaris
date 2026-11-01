Back to [[plans/125-issue-refiner/overview]]

# Phase 9 — Question state on orders

## Goal

Store each order's open questions as structured state, seeded once from the issue description.

## Changes

- `internal/state/state.go`:
  - add `Questions []QuestionNode` to `OrderNode`
  - copy it in `Clone`
- `internal/reducer/reducer.go`: in `reduceSchedulePromoted`, when an order is created, seed its questions from `issuedraft.ParseOpenQuestions` on the issue description.
  - A rework round keeps the questions it already has. It doesn't seed again.

## Data structures

- `QuestionNode`:
  - ID: stable, `q1`, `q2` … per order
  - text
  - status: `open`, `answered` or `dismissed`
  - resolution text (the answer, or the dismissal reason)
  - who raised it and who resolved it: an agent ID or `human`
  - a list of defer notes (who and why)

## Routing

`claude` / `claude-opus-5-5` (Implementation)

## Verification

**Static:** `pnpm check`.

**Runtime:** reducer tests.
- A description with the heading seeds N open questions with stable IDs.
- A description without it seeds none.
- Promoting again or replaying doesn't duplicate questions.
- A rework round keeps the existing questions.
