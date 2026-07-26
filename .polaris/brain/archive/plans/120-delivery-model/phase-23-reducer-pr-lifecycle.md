Back to [[plans/120-delivery-model/overview]]

# Phase 23 — Reducer: PR Lifecycle

**Depends on:** 19, 21. **Lane:** C3 (23, then 24; both edit `reducer.go`).

## Goal
Pure reducer handlers for a delivered order's PR lifecycle.

**Constraint (verified):** `reduceStageCompleted` sets `OrderCompleted` once every stage is terminal (`reducer.go:235`). So the move into review happens **inside** `reduceStageCompleted`, not through a separate event.

## Changes
- **`internal/reducer/reducer.go`:**
  - **Dispatch doesn't overwrite `landing`:** `reduceDispatchRequested` and `reduceDispatchCompleted` (`:127,162`) set `OrderActive` only when the order is `OrderPending`, so a `landing` order stays `landing` while its `land` stage runs. (This moved here from phase 21.)
  - **`reduceStageCompleted`:**
    - if the payload carries a non-empty `head_sha`, set `Delivery.HeadSHA`; phase 25 puts it there
    - when every stage is terminal **and** `Delivery != nil && Delivery.Branch != "" && Delivery.HeadSHA != Delivery.BaseSHA`:
      - an `active` order becomes `in_review`, sets `ReviewRequestedAt = event time`, and emits `publish_pr`
      - a `landing` order stays `landing` and waits for `pr_merged`
    - orders without `Delivery`, or with no changes, keep today's path to `OrderCompleted`
  - **`pr_opened`** `{order_id, pr_number, pr_url, draft}`: sets `PRNumber`, `PRURL` and `PRDraft`. Does nothing if `PRNumber` is already set.
  - **`pr_updated`** `{order_id, pr_number, draft}`: updates **only** `PRDraft`. `HeadSHA` is owned by local events (`stage_completed`, and `rebase_completed` from phase 35), because stage commits are local until they're pushed.
  - **`pr_merged`** `{order_id, pr_number, merge_sha}`:
    - from `in_review` or `landing`: the order becomes `completed` and emits `delete_branch`
    - from `active`: ignored (the poller sends it again later)
  - **`pr_closed`** `{order_id, pr_number}`: any non-terminal status becomes `cancelled`, emitting `delete_branch`.
  - **`issue_cancelled_external`** `{order_id}`: any non-terminal status becomes `cancelled`, emitting `github_close_pr` (only if `PRNumber > 0`) and `delete_branch`. This covers a tracker cancel with or without a PR.
  - The `delete_branch` handler (phase 34) also removes the worktree. Don't rely on the legacy `cleanup` effect, which phase 20 marks deferred and never runs.
- **Idle and schedule checks (moved here from phase 21, whose premise was wrong):**
  - `hasNonScheduleOrders` (`loop/schedule.go:33`) counts every non-schedule order whatever its status. `legacyOrderStatus` in `internal/projection/projection.go` maps `in_review` and `landing` to `active`.
  - Add `in_review` and `landing` to `orderx.OrderStatus`, and make `legacyOrderStatus` pass them through.
  - Make `hasNonScheduleOrders` skip `in_review` orders, so they don't block scheduling or idling. `landing` still counts, because its `land` stage is live work.
  - Add a test for both.
  - Confirm that phase 19 removed the code that rebuilt `StageNode`s from legacy orders and dropped `Kind` and `ReviewRound`.
  - **Status audit from the phase 21 review.** Check each of these handles `in_review` and `landing`, or was already deleted by phases 19 and 26:
    - `loop/canonical_checkpoint.go` `legacyOrderStatusToCanonical`. This is now the one-time import only; an imported order is never `in_review` or `landing`, so it only needs to not break.
    - `loop/canonical_view.go` `legacyOrderStatus` / `legacyOrderFromNode`, the single canonical-to-legacy adapter that dispatch reads since phase 19. `canonicalOrderStatusToLegacy`, `RouteCompletion` and `AdvanceOrder` were deleted by phase 19.
    - `internal/projection` `legacyOrderStatus`, plus `orderx.ValidateOrderStatus`. This is the same mapping as `loop/canonical_view.go`, from the phase 19 review. When you add `in_review` and `landing`, share one mapping, or add a parity test over every canonical stage and order status, so the `orders.json` writer and the loop can't drift.
    - `loop/orders.go` `advanceOrder`, `failStage`, `busyTargets` and `activeOrderIDs`: legacy helpers that only tests use after phase 19. Delete them if they're still test-only.
    - every place in the reducer that sets `OrderActive` (around `reducer.go:127,162,505,556,620`); they must not overwrite `landing`
    - `loop/reconcile.go` `collectMergingStages`
- **`internal/ingest/types.go`:** register `pr_opened`, `pr_updated`, `pr_merged`, `pr_closed`, `issue_cancelled_external`.
- **New effect kinds:** `EffectPublishPR = "publish_pr"`, `EffectDeleteBranch = "delete_branch"`, `EffectGitHubClosePR = "github_close_pr"`. Their handlers arrive in phase 34. Until then they stay pending, because phase 20 only runs registered kinds.
- **Duplicate events** are caught by state checks plus a matching `pr_number`, not by a list of keys.

## Data structures
One payload struct per event.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** a transition-table test in `internal/reducer/delivery_test.go` covering every (status × event) pair, including illegal ones. Each row asserts `Validate() == nil`, and applying the same event twice is a no-op. Also:
  - dispatch on a `landing` order keeps it `landing`
  - a `HeadSHA == BaseSHA` order completes normally
  - `pr_updated` never changes `HeadSHA`
  - `issue_cancelled_external` with no PR emits no `github_close_pr`
- **Runtime:** none yet.
