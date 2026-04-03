Back to [[plans/120-delivery-model/overview]]

# Phase 21 — Delivery State Types

**Depends on:** 15. **Lane:** C3. These are types only, so this can run in parallel with 16–19; rebase onto them.

## Goal
Define the data model for orders delivered as PRs, before writing any logic.

## Changes
- **`internal/state/state.go`:**
  - New order statuses: `OrderInReview = "in_review"` and `OrderLanding = "landing"`. Both are non-terminal and never treated as failed.
  - `StageKind` with values `work`, `proof`, `revise`, `land`, `resolve`. Empty means `work`. It's serialised as JSON `kind,omitempty` on `StageNode`.
  - `StageNode.ReviewRound int`: the round in which the stage was appended (0 for the original pipeline).
  - `OrderNode.Delivery *OrderDeliveryNode`.
  - `Validate` (`:375`; no production callers today): the "an active order can't have every stage terminal" rule applies only to `OrderActive`.
  - `Clone` deep-copies `Delivery`.
  - Note that there's no order-level `IsBusy`. Busy counting is `OrderBusyIndex` (`:302`) plus `atMaxConcurrency` (`loop/cook_spawn.go:35`), and both count only busy *stages*, so `in_review` orders already don't count. Add a test that proves it.
- **`internal/dispatch/dispatch.go:75`:** `PlanDispatches` also lets `OrderLanding` orders dispatch, so their `land` stage can run.
- **Not in this phase:** the reducer change that stops dispatch from overwriting `landing` belongs to phase 23. This phase doesn't touch `reducer.go`, so it can run alongside phase 16.
- **Idle and schedule checks:** `hasNonScheduleOrders` and the projection at `internal/projection/projection.go:395` count only pending and active orders, so `in_review` orders don't block scheduling or idling.
- **`internal/projection/` and `internal/snapshot/types.go`:** pass the new statuses, `Kind`, `ReviewRound` and `Delivery` through unchanged.

## Data structures
`OrderDeliveryNode`:
- `Branch`
- `BaseSHA`, `HeadSHA`
- `PRNumber`, `PRURL`, `PRDraft`
- `ReviewRound`
- `ReviewRequestedAt`
- `TrackerRef{Provider, ID, Key, URL}`
- `LastExternalState`, `LastExternalRound`
- `LastLandError`
- `SyncPending`

The proof manifest path is derived from `Layout.ProofState(order)`, not stored.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `Validate`, `Clone` and JSON round-trip tests with `Delivery` set
  - a `PlanDispatches` test: a `landing` order with a pending `land` stage dispatches
  - a test that an `in_review` order doesn't count toward concurrency
- **Runtime:** none. Nothing produces these yet.
