Back to [[plans/125-issue-refiner/overview]]

# Phase 8 — Dialog review step and Refine toggle

## Goal

Make the user-facing flow: compose → refining → review → filed. Turning Refine off files the text exactly as written.

## Changes

- `ui/src/lib/new-issue.ts`:
  - add `refine` to `IssueDraft` (default on)
  - add the command builders for the phase 6 actions
  - keep `validateDraft` limits in sync with the server
- `ui/src/components/NewIssueDialog.tsx`:
  - a Refine switch beside "Raise PR", styled the same (green when on)
  - **Refining** state: progress, with Cancel (= discard)
  - **Review** state:
    - each section editable
    - a rendered preview
    - the suggested split, shown read-only
    - open questions editable: the user can answer or delete them here, and anything left goes to Linear as open
  - actions: Accept, Regenerate, Discard
  - **Failed** state: the error, with Regenerate or "File as written"

## Rules

- The dialog follows one request ID from start to "created", as it does today.
- Closing the dialog while refining doesn't leak a draft: it sends discard.
- The raise-PR label still applies on accept.

## Routing

`claude` / `claude-opus-5-5` (Implementation, UI judgment). Use `frontend-design` and `make-interfaces-feel-better`.

## Verification

**Static:** `pnpm check` (tsc and lint).

**Runtime:**
- Unit tests for the command builders and the status narrowing.
- In the browser (`run` skill), screenshot each state:
  - Refine off → filed unchanged
  - Refine on → review → edit a field → Accept → the Linear issue holds the edited text
  - Regenerate → a new draft
  - Discard → gone from the snapshot
