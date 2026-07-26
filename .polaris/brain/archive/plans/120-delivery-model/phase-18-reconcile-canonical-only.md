Back to [[plans/120-delivery-model/overview]]

# Phase 18 — Startup Reconcile From Canonical State Only

**Depends on:** 17. **Lane:** C1.

## Goal
Startup reconciliation reads only `l.canonical` and changes state only through events.

**Facts:**
- `pending_review.go` already rebuilds from canonical state (`loadPendingReview:107`, `writePendingReview:76`), and `pending-review.json` is already a projection.
- The lossy review → active → running round trip is fixed by phase 19.
- The schedule-order restart defect comes from the reducer ignoring existing IDs (`reducer.go:429`) together with the legacy `hasScheduleOrder` check (`reconcile.go:151`). Phase 16's `order_created` replace rule fixes the reducer side.

## Changes
- **`loop/reconcile.go`:**
  - `ensureScheduleOrderPresent` (`:151`) checks canonical state for a non-terminal `schedule` or `oops-bootstrap-schedule` order, then emits `order_created`
  - `recoverAdoptedSessions` (`:102`) reads canonical orders, not `currentOrders`
  - `reconcileStaleDispatchStages` (`:239` direct write, `:244` `mutateOrdersState`) emits **`stage_reset`** `{order_id, stage_index, reason}`: dispatching or running stages go back to pending, and the attempt is marked failed
  - `reconcileFailedOrders` (`:303`) is the only archival of failed orders, and it works through the reverse-sync delete today. It emits **`order_archived`** `{order_id}`, which deletes the node.
    - It **skips orders that have `Delivery` set** (from phase 21 onwards; guard on the nil field so this compiles now). Those stay `failed`, keep their branch, PR and tracker link, and resume on the same branch through `requeue`.
  - `handleAlreadyAdoptedStage` (`:438`, direct write) emits `session_adopted`
- **`internal/ingest/types.go`** and **`internal/reducer/reducer.go`:** add `stage_reset` and `order_archived`.
- **Empty-snapshot guard (from the phase 17 review):** `emitEvent` with canonical state not yet loaded persists an empty snapshot, which a later `loadOrBootstrapCanonical` then trusts. `spawnSchedule`'s `dispatch_requested` can trigger this. Make `emitEvent` load or bootstrap canonical state first, or refuse when it isn't loaded, and add a test.
- **`server/server.go:294`:** keeps reading `pending-review.json`, which is a projection. Just confirm that.

## Data structures
Payloads for `stage_reset` and `order_archived`.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - reconcile fixtures pass
  - a new restart test: a snapshot with a stage in `review` is restarted, and the stage is still `review` with `PendingReviews` intact
  - a failed order is archived exactly once
  - `git grep -n 'mutateOrdersState(\|currentOrders()' loop/reconcile.go` returns nothing
- **Runtime:** park a review in a temp repo, restart, and the review is still listed and its diff loads.
