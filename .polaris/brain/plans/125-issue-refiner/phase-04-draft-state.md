Back to [[plans/125-issue-refiner/overview]]

# Phase 4 — Draft state and events

## Goal

Give drafts real canonical state, driven by reducer events, so the refine lifecycle survives restarts and shows up in the snapshot.

## Changes

- `internal/state/`:
  - add `IssueDrafts map[requestID]IssueDraftNode`
  - copy it in `Clone`
- `internal/ingest/types.go`, five new events:
  - `issue_draft_requested`
  - `issue_draft_refined`
  - `issue_draft_failed`
  - `issue_draft_discarded`
  - `issue_draft_accepted`
- `internal/reducer/issue_draft.go` (new): one handler per event, registered in `reducer.go`.

## Data structures

- `IssueDraftNode`:
  - request ID
  - status: `refining`, `ready`, `failed` or `accepted`
  - the raw input (title, description, labels, priority)
  - the parsed `Draft` once ready
  - an error message
  - an attempt count (regenerations)

## Transitions

| Event | Moves | Notes |
|-------|-------|-------|
| requested | → `refining` | |
| refined | `refining` → `ready` | |
| failed | `refining` → `failed` | |
| requested again | `ready` or `failed` → `refining` | a regenerate; bumps the attempt count |
| accepted | `ready` → `accepted` | plans the existing `tracker_create` effect with the same request ID and the user-edited fields |
| discarded | any → removed | |

- An event that doesn't fit the current status is a no-op. A replay must not plan a second create.
- The raw-input path (`issue-create`) is unchanged.

## Routing

`claude` / `claude-opus-5-5` (Implementation)

## Verification

**Static:** `pnpm check`.

**Runtime:**
- Reducer table tests cover every transition.
- Replaying an accepted draft plans exactly one effect, and the effect ID equals `create:<requestID>`.
