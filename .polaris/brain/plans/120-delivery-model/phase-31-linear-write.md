Back to [[plans/120-delivery-model/overview]]

# Phase 31 — Tracker Writes as Effects (Claim, Workpad, Link, Transitions)

**Depends on:** 20, 23, 24, 30. **Lane:** E1.

## Goal
Polaris claims issues, keeps one workpad comment up to date, attaches the PR link and moves issue states. All of it runs through effect handlers, so it's idempotent and retried on crash.

## Changes
- **Local tracker:** register the same effect kinds against `tracker/local`. Transitions write `tracker-local.json`; workpad and link calls do nothing.
- **`tracker/linear` writes:**
  - **Phase 30 made Linear `Transition` a logged no-op** with no network call, because the direct done call in `cook_completion.go` would otherwise stop the loop on any error. Replace the no-op here. When this phase moves the done transition into an effect, delete the direct call too, so a tracker error can never stop the loop; it can only fail an effect.
  - **Transition:** resolve state IDs once from `workflowStates`, then `issueUpdate(id, input: { stateId })`. To map a normalized state to a Linear state, use the `states` override first, then the name table from phase 30, then the first workflow state of the matching type (for example `in_review` → a `started` state named "In Review").
  - **Workpad:** list `issue.comments` and find the one containing `<!-- polaris:workpad -->`. Then either `commentUpdate(id, input: { body })` or `commentCreate(input: { issueId, body })`.
  - **Link:** `attachmentCreate(input: { issueId, url, title })`, which is idempotent per URL.
- **Effect handlers in `loop/effects.go`:** `tracker_transition`, `tracker_workpad`, `tracker_link`. Payload `{order_id, tracker_ref, …}`. If `TrackerRef` is nil, the reducer emits nothing. Phase 24's `reduceLandFailed` already emits `tracker_transition{in_review}` without that guard, so add the guard there too, and test that it emits nothing when there's no tracker ref.
- **Reducer hooks:**

  | Trigger | Effect |
  |---|---|
  | The order's first stage gets `dispatch_requested` | `tracker_transition{to: in_progress}` (the claim) |
  | `stage_completed`, `stage_failed`, `review_*`, `pr_opened` | `tracker_workpad` |
  | `pr_opened` | `tracker_link` |
  | Order moves to `in_review` (phase 23), or a land failure returns it to review (phase 24) | `tracker_transition{in_review}` |
  | `issue_cancelled_external` | `tracker_workpad` only (the tracker is already cancelled) |
  | `pr_merged` | `tracker_transition{done}` (replaces phase 29's direct call) |
  | `pr_closed` | `tracker_transition{cancelled}` |

  Each handler first reads the issue's current state and does nothing if it already matches. Linear's own per-team GitHub automation moves issues to In Progress on PR open and Done on merge (when the PR body says "Fixes"), and Polaris must not fight it.
- **TrackerRef population:** on `order_created` (phase 16), the loop looks up the mise backlog item with `id == order.ID` and puts `tracker_ref {provider, id, key, url}` in the payload. The reducer sets `Delivery.TrackerRef`.
- **New `delivery/workpad.go`:** a pure renderer from (order, stages, proof links, round) to markdown, including the marker comment.

Before shipping, check the comment mutation names against the Linear schema. They're confirmed as `commentCreate` and `commentUpdate`, but check the input shapes.

## Data structures
`Workpad{OrderID, Round, Stages[{Name, Kind, Status, Note}], PRURL, ProofLinks[]}`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - recorded-fixture tests for each mutation
  - golden tests for the workpad renderer
  - running the same upsert twice leaves one comment
  - the transition handler does nothing when the state already matches
  - reducer tests assert which effects each trigger emits
- **Runtime:** needs P1. On a real issue, the claim moves it to In Progress, and the workpad updates as stages finish. After several runs there's exactly one Polaris comment.
