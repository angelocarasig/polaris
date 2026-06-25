Back to [[plans/120-delivery-model/overview]]

# Phase 49 — Board View (Symphony-Style)

**Depends on:** 43, 45, 48. **Lane:** G3 (49 → 50 → 51).

## Goal
A board with the same columns you use in Linear (Todo → In Progress → In Review → Merging → Done), with one card per issue showing the live agent, the current stage and a proof thumbnail. It's how you'd see Symphony through Linear, inside Polaris.

**The board is read-only for moves.** The tracker is the source of truth, so there's no drag and drop. Actions are buttons that use phase 45's control actions.

Use `frontend-design` and `make-interfaces-feel-better`.

## Changes
- **UI `OrderStatus` (from the phase 43 review):** make the union match the Go order statuses exactly. Add `pending` and `cancelled`, and drop the UI-only `failing` unless something derives it.
- **Small UI leftovers (from the phase 48 review):**
  - `TreeView.tsx` uses one plain `status` string for orders and stages. Stages in `dispatching` or `review` get no active highlight, and `statusDotColors` has no entries for `dispatching`, `review`, `skipped` or `cancelled`. Type it as order vs stage status and cover every value.
  - The parked-stage "Skip" button in `Workpad.tsx` cancels the whole order. Relabel it "Cancel order".
  - `normalizeSnapshot` silently maps an unknown stage status to `pending`. Add a dev-mode `console.warn`.
- **Order completion time:** the Done column ("last 7 days") needs a `completed_at` on the snapshot order. Add it (from the last terminal stage's `CompletedAt`, or a reducer-set field) and regenerate.
- **`internal/snapshot/types.go`** and **`snapshot_builder.go`:** add `Backlog []IssueView`, taken from `mise.json` `backlog` (issues with no order yet) and regenerated with tygo.
- **New `ui/src/routes/board.tsx`** and **`ui/src/components/Board.tsx`:**

  | Column | Shows |
  |---|---|
  | Todo | Eligible backlog issues with no order |
  | In Progress | Orders that are `pending` or `active` |
  | In Review | `in_review` |
  | Merging | `landing` |
  | Done | Completed in the last 7 days |

  - **Card:** issue key and title; current stage and kind with a live agent status dot; the newest screenshot as a thumbnail; PR number; review round; a blocked badge.
  - **In Review cards** get Approve and Request changes buttons, reusing phase 45's dialog.
  - Clicking a card opens the review page (`?order=`) or the agent feed.
- **Navigation:** add a Board link to the sidebar and make it the default route.

## Data structures
`IssueView{Key, Title, State, URL, Labels, BlockedBy, Priority}`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** vitest: column assignment for each status, card contents, Approve visible only on In Review.
- **Runtime:** with three local-tracker issues at different stages, the board shows them in the right columns and updates live as the loop runs. Take a screenshot.
