Back to [[plans/120-delivery-model/overview]]

# Phase 45 — Review Header, New Review Actions, Remove Old Pending Review

**Depends on:** 20, 24, 31, 32, 33, 34, 35, 43. It runs after 35 because both edit the reducer. **Lane:** G2.

## Goal
The review page header shows the issue and the PR. The action buttons map to the new model, and the old per-stage pending-review path is deleted.

| Button | What it does |
|---|---|
| **Approve** | Sets the tracker issue to `merging`. |
| **Request changes** | Posts your comment on the PR, then sets the issue to `rework`. |
| **Close** | Sets the issue to cancelled and closes the PR. |

Use `make-interfaces-feel-better`.

## Changes
- **Retry publish (from the phase 34 review):** a `publish_pr` that fails permanently sets `Delivery.LastPublishError` and leaves the tracker alone. Show it in the review header, and add a `retry-publish` control (allow-listed in `parseControlRequest`) that re-plans `publish_pr` for an `in_review` order through a reducer event. `github_pr_comment` (the effect kind and payload) already exists from phase 34.
- **Cancel stops the live cook (from the phase 33 review):** `controlSkip` (`order_cancelled`) marks the order cancelled but never kills its running session. After the event applies, call phase 33's `stopOrderCook`, as `pr_closed` does. Add a test.
- **`loop/control.go`, `loop/control_review.go`, `server/ws_hub.go:353-360` (the `parseControlRequest` allow-list):**
  - add the actions `review-approve`, `review-rework` (with a comment) and `review-close`
  - each control handler checks the order is `in_review`, then emits **`review_action_requested{order_id, action, round, comment}`** (registered in `internal/ingest/types.go`). The reducer, which alone writes the effect ledger (phase 20), emits:
    - approve: `tracker_transition{merging}`
    - rework: `github_pr_comment{body}` first, then `tracker_transition{rework}`. They run in order, because effects for one order are sequential (phase 20), so the poller collects the comment.
    - close: `tracker_transition{cancelled}` and `github_close_pr`
  - `EffectID` is `<action>:<order>:<round>`, so a second request for the same round does nothing
  - the acknowledgement means "queued"; the state change itself comes from the poller (phase 33), so there's one path
  - with the local tracker, `tracker_transition` writes `tracker-local.json`, so it all works without Linear
  - **delete** `merge`, `reject` and `request-changes`, the old `stage_review_*` reducer handlers, `loop/pending_review.go`, `PendingReviews` in state, projection and snapshot, `pending-review.json`, the `tygo.yaml` loop package, `generated-loop-types.ts` and `buildReview`
  - keep `park-review`, and add both `park-review` and `add-stage` to the server's `parseControlRequest` allow-list. The loop handles them, but the REST and WebSocket API rejected them as "unknown action" (from the phase 17 review).
  - point the diff endpoint at the order worktree (phase 47 finishes this)
- **New `ui/src/components/ReviewHeader.tsx`:**
  - the issue key and title, linking to the tracker, with a status pill
  - the PR number, linking to GitHub, with draft or ready
  - the branch, review round, head SHA, and `LastLandError` if there is one
  - a "Sent to tracker, waiting for sync…" state between clicking and the status changing
- **`ui/src/client/types.ts`, `ReviewList.tsx:43-66`, `ReviewBanner.tsx`, `ReviewList.test.tsx`:** use the new actions and list `in_review` orders from the delivery view.

**Phase-size exception:** the deletion of the old pending-review path spans many files, and the compiler checks it. If the diff gets too big to review, split the work into 45a (new actions and header) and 45b (deletion), in that order.

## Data structures
New `ControlCommand` union members and Go payloads.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - Go control and reducer tests: each action emits the right effects, replaying does nothing, acting on a non-`in_review` order is rejected, and rework runs the comment before the transition
  - vitest for `ReviewHeader` (draft, ready, round 2, land error, waiting state)
  - `git grep -n -E 'PendingReview|pending-review.json|request-changes' -- '*.go' '*.ts' '*.tsx'` returns nothing except `park-review`
- **Runtime:** with the local tracker and P2, click Approve. Within one poll the order is `landing` and a `land` stage starts. Take a screenshot.
