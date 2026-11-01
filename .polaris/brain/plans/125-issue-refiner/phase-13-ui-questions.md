Back to [[plans/125-issue-refiner/overview]]

# Phase 13 — Questions in the UI

## Goal

The human is the last reviewer. They can see and settle questions in the order view, and they see why Approve is blocked.

## Changes

- `internal/snapshot/types.go` and the builder:
  - add `Questions []QuestionView` and the blocker reason to `OrderView`
  - regenerate the UI types
- `ui/src/components/`, an order questions panel:
  - shows each question's status, who raised and resolved it, and its defer notes
  - for open questions: answer, dismiss (with a reason) and add
  - sends the phase 10 controls as `human`
- The order view's Approve button is disabled while questions are open. Its label gives the count ("Approve — 2 open questions").

## Routing

`claude` / `claude-opus-5-5` (Implementation, UI). Use `frontend-design`, `make-interfaces-feel-better` and `react-best-practices`.

## Verification

**Static:** `pnpm check`.

**Runtime:** in the browser (`run` skill), with screenshots:
- an order with open questions shows them and Approve is disabled
- answering the last one enables Approve
- a dismissal requires a reason
- the panel updates live when a reviewer agent acts
