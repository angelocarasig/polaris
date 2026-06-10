Back to [[plans/120-delivery-model/overview]]

# Phase 48 — Workpad (Progress Checklist)

**Depends on:** 31, 43, 45. **Lane:** G2.

## Goal
Check on an order in progress at a glance. The stage rail becomes a workpad checklist that matches the Linear workpad comment (phase 31): stage name, kind, status, duration and proof chips, with a "Round N" separator before each `revise` stage.

## Changes
- **UI `StageStatus` (from the phase 43 review):** `ui/src/client/enums.ts` still lists `active`, which the snapshot never sends, and lacks the canonical `dispatching`, `running`, `review` and `skipped`. So `StageRail`'s `status === "active"` check never matches. Make the union match the Go stage statuses exactly, and fix every comparison.
- **`ui/src/components/StageRail.tsx`** becomes **`Workpad.tsx`** (CSS `.stage-rail` at `polaris.css:1609` becomes `.workpad`).
  - It includes the `revise`, `land` and `resolve` stages the reducer adds.
  - **Parked stages (from the phase 45 review):** a stage parked with `park-review` (status `review`) now has no review UI. The old pending-review panel was deleted. In the workpad, show the parked stage's blocking message and an **Advance** button (the `advance` control), plus Skip.
  - Durations come from `StartedAt` and `CompletedAt` (phase 43).
  - Proof chips link to the Conversation tab.
- **`ui/src/components/ContextPanel.tsx:185-203`:** use `Workpad`, linking to the issue and PR. `AgentFeed.tsx:153` keeps `ReviewBanner`, updated in phase 45.
- **Tests:** update `ContextPanel.test.tsx` and add `Workpad.test.tsx`.

## Data structures
None beyond the generated types.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** vitest covering an active order, review round 2, a landing order and a failed stage.
- **Runtime:** during a live order, the workpad advances as stages finish and matches the Linear or local workpad. Take screenshots at two points.
