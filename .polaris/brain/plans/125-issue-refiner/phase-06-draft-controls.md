Back to [[plans/125-issue-refiner/overview]]

# Phase 6 — Draft controls

## Goal

Let the UI start, regenerate, accept and discard a draft.

## Changes

- `server/ws_hub.go`: add the new actions to the allowlist:
  - `issue-draft`: start, or regenerate with the same request ID
  - `issue-draft-accept`: carries the edited title, description, labels and priority
  - `issue-draft-discard`
- `server/server.go` (`controlRequest`): add the fields these actions need.
- `loop/control.go`: map each action to its phase 4 event.
  - Validate accept fields with `tracker.NormalizeCreate` at this boundary.
  - An accept carries the final rendered text, so user edits always win over the draft ([[principles/boundary-discipline]]).

## Data structures

No new types. The accept payload has the same shape as `CreateInput`.

## Routing

`claude` / `claude-sonnet-5-5` (Scaffolding): mechanical wiring that follows `issue-create`.

## Verification

**Static:** `pnpm check`.

**Runtime:**
- Server tests:
  - each action parses
  - an over-limit accept is rejected with the `NormalizeCreate` error
  - an unknown action is still rejected
- A loop test: accepting a `ready` draft produces exactly one ledger create.
