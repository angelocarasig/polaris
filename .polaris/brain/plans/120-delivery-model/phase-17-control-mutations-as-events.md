Back to [[plans/120-delivery-model/overview]]

# Phase 17 — Control Commands and Loop Order Mutations as Reducer Events

**Depends on:** 16. **Lane:** C1.

## Goal
Every remaining caller of `mutateOrdersState`, and every direct write to canonical state outside the reducer, goes through reducer events instead.

## Changes
- **`internal/ingest/types.go`** and **`internal/reducer/reducer.go`:** add these events:

  | Event | Payload | Effect |
  |---|---|---|
  | `order_edited` | `{order_id, stage_index, title?, prompt?, task_key?, provider?, model?, skill?}` | Changes the first pending stage only. |
  | `order_cancelled` | `{order_id, reason}` | Non-terminal stages and the order become cancelled; emits a `cleanup` effect. |
  | `order_requeued` | `{order_id}` | Failed or cancelled stages become pending, and so does the order. |
  | `orders_reordered` | `{order_ids[]}` | Sets `Sequence`. |
  | `stage_added` | `{order_id, stage}` | Inserted after the last completed or failed stage. |
  | `order_removed` | `{order_id, reason}` | Deletes the order. |

  Every handler checks state first, so applying it twice changes nothing.
- **`loop/control_orders.go`:**
  - `enqueue` (`:73`) emits `order_created`, not a second, partial `schedule_promoted`
  - `edit-item` (`:81`), `skip`, `requeue` (`:184`; delete its `syncCanonicalOrderFromLegacy`) and `reorder` emit their events
- **`loop/control_scheduler.go`:** `add-stage` (`:82`) emits `stage_added`. `advance` (`:15`) already emits `stage_completed` and only needs `refreshLegacyMirror`.
- **Other places that change orders directly:**
  - `cook_spawn.go:211` (dispatch failure): use `stage_failed` only
  - `cook_completion.go:315` (inject schedule after bootstrap): `order_created`
  - `cook_completion.go:471` (`removeOrder`): `order_removed`
  - `cook_completion.go:489` (direct canonical write): an event
  - `schedule.go:369` (`rescheduleForChefPrompt`): `order_removed` for each order, then `order_created` for the schedule order
  - `pending_review.go:161` (direct canonical write): `stage_review_rejected`, the existing event. Don't add a new one.

- **Remaining legacy-first writers, found in phase 16:**
  - `auditOrders` (`loop/order_audit.go`)
  - `removeOrder`, which also deletes canonical orders directly
  - `cancelSupersededCook` on the resume path
  - the schedule injection in `advanceAndPersist` after the oops bootstrap order completes (`cook_completion.go`), which uses `prependOrder` plus `syncCanonicalOrderFromLegacy`. Use phase 16's `createScheduleOrder()` / `order_created`.

  Convert all of them to events, and keep calling `refreshLegacyMirror` after each one.
- **From the phase 16 review:**
  - **Routing defaults for `enqueue`:** run `ApplyOrderRoutingDefaults`, and the same normalization as promotion, on the order before emitting `order_created`. The per-cycle defaults pass is gone.
  - **Consistent promotion-failed event:** emit `LoopEventPromotionFailed` from `recoverFromOrdersValidationError` too, like the rejected-file path.
  - **Incoming `failed` status:** reject an incoming order whose status is `failed` (or any terminal status) at promotion in `NormalizeAndValidateOrders`. Today `order_created` ignores the incoming status and would create a pending order.

Command idempotency still comes from `processedIDs`, rebuilt from `control-ack.ndjson` (`control.go:30-50`), and the handlers' state checks make re-applying safe.

## Data structures
One payload struct per event, in `internal/ingest` or wherever the existing payloads live.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - a reducer table test per event, including applying it twice
  - the existing `loop/control_test.go` passes
  - `git grep -n 'mutateOrdersState(' loop/ | grep -v _test` lists only the callers phase 18 handles: `reconcile.go`
- **Runtime:** against a running temp loop, `curl -X POST /api/control` with enqueue, skip, requeue and add-stage each changes `state.json`. Replaying the same command ID changes nothing.
