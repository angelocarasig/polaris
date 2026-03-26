Back to [[plans/120-delivery-model/overview]]

# Phase 20 — Effect Executor

**Depends on:** 15. **Lane:** C2, can run in parallel with 16–19. It only shares the drain hook in `loop/loop.go`; rebase onto C1.

## Goal
Make reducer effects real for **new** effect kinds, without double-running what the loop already does imperatively.

**Verified:**
- `EffectMerge` is produced only at `reducer.go:217`
- `MarkRunning`, `MarkDone` and `MarkFailed` are called only in `restoreEffectLedger` (`canonical_checkpoint.go:239-253`)
- the ledger already records `dispatch`, `cleanup`, `write_projection` and `ack`, which the loop also does imperatively, so a generic executor would run them twice
- on restore, `running` records stay running, and `MarkRunning` accepts only pending ones

## Changes
- **New `loop/effects.go`:**
  - an `EffectHandler` registry keyed by effect kind
  - each cycle, pending effects of **registered** kinds start off the main goroutine
  - results come back on a channel, drained in `runCycleMaintenance` (`loop/loop.go:574-595`), and the loop is woken with `enqueueRuntimeCycle`
  - results are applied as events on the main goroutine
  - **ordering:** effects with the same `order_id` run **one at a time, in ledger order**; effects for different orders can run at once (cap: 4)
  - **result events,** registered in `internal/ingest/types.go`:
    - `effect_completed{effect_id, payload}`: marks the effect completed, using the existing `EffectResultCompleted`
    - `effect_failed{effect_id, error, retry_at}`: retries with exponential backoff from 30s, at most 5 attempts, then the effect stays failed and shows in the snapshot (`EffectResultFailed`)
  - a handler may also return **one follow-up domain event** (e.g. `pr_opened`, `rebase_completed`), which is applied right after `effect_completed`
  - **only the reducer writes the ledger.** Code outside it (control handlers, the poller) asks for effects by emitting an event whose handler adds them.
- **`internal/reducer/ledger.go`:**
  - legacy kinds (`dispatch`, `cleanup`, `write_projection`, `ack`, `merge`) are marked done as soon as they're recorded, with `Status: deferred`; they're never executed
  - add `Requeue(id)`: on restore, `running` goes back to `pending`, so handlers must be idempotent against external state
  - add `Compact(keep int)`: keep the newest 200 done or failed records
- **`loop/canonical_checkpoint.go`:** persist the checkpoint after each Mark* call.
- **Test-only effect kind `noop_test`.**

## Data structures
- `EffectHandler` (`func(ctx, Effect) EffectResult`)
- `EffectResult{EffectID, Status(EffectResultCompleted|EffectResultFailed), Payload, FollowUp *ingest.StateEvent, Err}`

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:** tests that:
  - a registered effect runs once
  - a legacy kind never runs
  - a crash mid-run (simulated by restoring a ledger with a `running` record) re-runs it once
  - the ledger stays at or under 200 done records after 1000 effects
  - two effects for the same order run in ledger order, never at the same time
  - a failing effect retries with backoff and stops at 5 attempts
  - a follow-up event is applied after `effect_completed`
- **Runtime:** none user-facing yet. The first real handlers arrive in phase 31 (Linear writes) and phase 34 (publish), and phase 53 tests them end to end.
