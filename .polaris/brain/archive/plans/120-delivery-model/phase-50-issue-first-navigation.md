Back to [[plans/120-delivery-model/overview]]

# Phase 50 — Issue-First Navigation

**Depends on:** 49. **Lane:** G3.

## Goal
The sidebar is organised around issues rather than agents and sessions. Each issue groups its order, stages, agent sessions, PR and review.

## Changes
- **Board leftovers (from the phase 49 review):**
  - `internal/snapshot` `unorderedBacklog` treats every order as delivering its issue. An issue whose order was cancelled, or completed more than 7 days ago, is then on neither Todo nor the board, even when the tracker still lists it as eligible. Stop counting **cancelled** orders as delivering, and add a test.
  - The blocked badge's `title` tooltip sits under the card's stretched-link overlay. Raise it with `board-card-raised`.
- **`ui/src/components/Sidebar.tsx`:**
  - top level: issues grouped by board column, in board order
  - expanding an issue shows its stages, each linking to that stage's agent feed, plus "Review" when it's `in_review`
  - orders with no issue (schedule, meditate, infrastructure) go under "System"
- **New `ui/src/routes/issues.$key.tsx`:** an issue page with the header (reused from `ReviewHeader`), the workpad, the latest agent feed, and a link to the review.
- **Tests:** update `Sidebar.test.tsx` (if present) and add a test for the issue route.

## Data structures
None new.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** vitest for grouping, the System bucket and links.
- **Runtime:** you can get from the board to an issue, to a stage's agent feed and back without dead ends. Take a screenshot.
