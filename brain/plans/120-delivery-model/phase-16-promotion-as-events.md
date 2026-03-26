Back to [[plans/120-delivery-model/overview]]

# Phase 16 — Order Creation and Promotion as Reducer Events

**Depends on:** 15. **Lane:** C1 (16 → 17 → 18 → 19 run serially; they share `state_orders.go`, the bridge and `loop_cycle_pipeline.go`).

## Goal
Start finishing plan 115 phase 7: promotion, schedule injection and normalization create or amend orders **only** through reducer events. Until phase 19, the legacy `l.orders` copy is refreshed *from* canonical state after each event.

**What's there today (verified):**
- These paths call `writeOrdersState` directly in `loop/loop_cycle_pipeline.go`:
  - `:64` promotion
  - `:216` mise schedule inject
  - `:236` bootstrap schedule
  - `:254` routing defaults
  - `:321` normalize
  - `:355` validation repair
- `consumeOrdersNext` (`loop/orders.go:302`) takes a legacy `OrdersFile`. It reaches canonical state through `syncCanonicalOrderFromLegacy` (`:77`) and `trackCanonicalOrder` (`:200`).
- `schedule_promoted` (`internal/reducer/reducer.go:429`) ignores any existing order ID, including terminal ones. That's why failed-order replacement (`orders.go:362`) and re-creating the fixed-ID `schedule` order can't work through events today.

## Changes
- **`loop/orders.go`:** `consumeOrdersNext(nextPath, canonical state.State) ([]IncomingOrder, error)` is pure. It parses, then applies `NormalizeAndValidateOrders` and `ApplyOrderRoutingDefaults` to the **incoming** orders only.
- **`internal/ingest/types.go`:** register `order_created` and `order_amended` in `allEventTypes`. Unknown types are silently ignored at `reducer.go:39`.
- **`internal/reducer/reducer.go`:**
  - **`order_created`** `{order_id, title, plan[], rationale, stages[], metadata}`: creates a new order, or replaces one that has reached a terminal state. That covers `shouldReplaceFailedOrder` and the `schedule` re-injection.
  - **`order_amended`** `{order_id, stages[]}`: keeps the completed prefix plus the current stage (port `mergeAmendedActiveOrder`). It's refused unless the status is `pending` or `active`, so phase 21's new statuses are protected automatically.
- **`loop/loop_cycle_pipeline.go`:**
  - each of the six paths above emits one of the two events
  - delete the per-cycle re-normalization and routing-default pass over *existing* orders
  - `recoverFromOrdersValidationError` never replaces canonical orders (today it wipes everything to a schedule order at `:354`)
  - convert `ensureScheduleIfNeeded` and `bootstrapScheduleIfEmpty` to `order_created`
- **Bridge, until phase 19:** add `l.refreshLegacyMirror()`, which sets `l.orders = projection.LegacyOrdersFile(l.canonical)`. Export the existing `legacyOrdersFileProjection` for this. Call it after every emitted event.

## Data structures
`IncomingOrder` is the normalized order plus a `created` or `amended` intent. Event payloads reuse `state.StageNode`.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - reducer tests: create, replace a terminal order, amend an active order, refuse to amend a non-active order, the duplicate-create no-op
  - `go test ./... && pnpm run fixtures:loop`, with no fixture expectation changed
- **Runtime:** one scheduling cycle in a temp repo promotes the orders, and `state.json` and `orders.json` agree. `git grep -n writeOrdersState loop/loop_cycle_pipeline.go` returns nothing.
