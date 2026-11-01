Back to [[plans/125-issue-refiner/overview]]

# Phase 7 — Draft snapshot view

## Goal

Show drafts to the UI.

## Changes

- `internal/snapshot/types.go`:
  - add `IssueDrafts []IssueDraftView`
  - type `Status` as a string union so the TS side narrows on it
- `internal/snapshot/snapshot_builder.go`: build views from `IssueDrafts`. A draft that is `accepted` hands off to the existing `IssueCreateView`, which uses the same request ID, so the dialog keeps following one ID.
- `ui/src/client/generated-types.ts`: regenerate with `pnpm --filter polaris-ui generate:types` ([[codebase/snapshot-changes-regenerate-ui-types]]).

## Data structures

- `IssueDraftView`:
  - request ID and status
  - the draft broken into sections, so the UI can edit each field
  - the rendered markdown preview
  - the error message
  - the attempt count

## Routing

`claude` / `claude-sonnet-5-5` (Scaffolding)

## Verification

**Static:** `pnpm check`. The regenerated types are committed.

**Runtime:**
- Builder tests for each status.
- A snapshot golden test for a `ready` draft.
