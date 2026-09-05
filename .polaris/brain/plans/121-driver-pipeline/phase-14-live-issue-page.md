Back to [[plans/121-driver-pipeline/overview]]

# Phase 14 — Live Issue Page (Steer the Driver)

**Depends on:** 1, 6, 7.

## Goal
The issue page is the cockpit for one ticket.

## Changes
- **Driver panel:** the driver's live feed (the existing feed component), with a **steer box** that sends to the driver by default and can target a chosen agent.
- **Agent roster:** each agent's role, model, status, last activity and current action. Live, through WebSocket snapshot updates. Each row opens that agent's feed, its brief and its report. Steer and stop per agent.
- **Plan and handovers:** `plan.md`, the decision log, each brief and report rendered as markdown, plus the reviewer's state chart rendered as a diagram.
- **Live diff:** the order branch's diff against its base, updated as agents commit, by reusing the review page's diff viewer. The server diffs the order worktree on demand and the client refreshes on new commits.
- **Live proof:** screenshots, the demo video, test and perf results as they're registered, in a gallery on the page (the area the user marked on the issue page).
- **Simulator queue** indicator.
- **Held stages:** a stage whose completion waits for an order-branch writer (phase 5 fixes, `heldCompletions`) shows "waiting for writer <agent id>", not just "running". Expose the hold in the snapshot to do it.
- **Agent details from phase 6:** each agent's criteria and resume count (`criteria`, `resumes` in canonical state) in the roster.
- **Superseded stages fold everywhere:** the sidebar stage list (`Sidebar.tsx`), the tree view (`tree-utils.ts`) and the tracker workpad comment fold superseded stages into the stage that re-ran them, as the issue page's workpad does since phase 1 (`superseded_by`, `earlier_attempts`).
- Keep the black and white surface theme.

## Tests
- Component tests for the roster, steer targeting, the handover viewer, the diff refresh and the gallery update.
- Mock-server screenshots for review.
