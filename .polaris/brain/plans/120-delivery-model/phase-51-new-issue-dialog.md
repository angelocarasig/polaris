Back to [[plans/120-delivery-model/overview]]

# Phase 51 — "New Issue" Dialog

**Depends on:** 30, 31, 49. **Lane:** G3.

## Goal
Create a ticket from Polaris. It's filed in the tracker with the opt-in label, so the loop picks it up on its own, with no trip to Linear.

## Changes
- **`tracker/tracker.go`:** add `Create(ctx, CreateInput{Title, Description, Labels[], Priority}) (Issue, error)`.
  - **Linear:** `issueCreate(input: { teamId, title, description, labelIds, priority })`. The team ID and label ID are resolved once at startup. Check the input fields against the schema before relying on them.
  - **Local:** appends `N. [ ] title #labels` under a "## Inbox" section of `.polaris/todos.md`, using and incrementing `next-id`, with a file lock.
- **Control action `issue-create`** (`loop/control.go`, the `server/ws_hub.go` allow-list):
  - emits **`issue_create_requested{request_id, title, description, labels, priority}`**, registered in `internal/ingest/types.go`
  - the reducer emits a `tracker_create` effect with `EffectID = create:<request_id>`
  - register the `tracker_create` handler in `loop/effects.go` for both trackers
  - add `Create` to the loop test `fakeTracker`
- **New `ui/src/components/NewIssueDialog.tsx`:**
  - title (required), description (markdown), labels; the opt-in label is preselected and locked
  - priority
  - opened from the board header and with the keyboard shortcut `c`
  - shows "Created ENG-124. It'll be picked up on the next sync."

## Data structures
`CreateInput`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - tracker tests: Linear against a recorded `issueCreate`; local appends with the right id, and two creates at once get distinct ids
  - vitest for the dialog's validation and submit
- **Runtime:** with the local tracker, create an issue from the dialog. It appears in `todos.md`, then in the Todo column, and is scheduled. With P1, the same works in Linear.
