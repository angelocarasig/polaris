Back to [[plans/120-delivery-model/overview]]

# Phase 19 — Delete the Legacy Reverse Sync and `l.orders`

**Depends on:** 18. **Lane:** C1.

## Goal
`orders.json` becomes purely a projection. Canonical state is the only source dispatch and reconcile read from.

**Verified:**
- `canonical_checkpoint.go:314` maps any status other than failed or completed to `active`
- `:324` rebuilds `StageNode`s and copies only Attempts and Merge (`:333-342`), so any new status or field would be wiped
- dispatch still reads the legacy copy: `planCycleSpawns` builds `Stage` from legacy at `loop_cycle_pipeline.go:403-421`, and so do `spawnPlannedCandidates`, `cancelSupersededActiveCooks`, `controlParkReview` and `controlAdvance`

## Changes
- **Delete:**
  - `syncCanonicalStateFromOrders`, `syncCanonicalOrderFromLegacy(At)`, `trackCanonicalOrder`, `ensureCanonicalOrderFromOrders`
  - `mutateOrdersState`, `writeOrdersState`, `mutateProjectedMirrorState`, `ensureOrderStageStatus`, `mirrorLegacyOrderFromCanonical`
  - `legacyOrderStatusToCanonical`, `canonicalMergeRecoveryFromLegacyStage`
  - the `refreshLegacyMirror` bridge from phase 16
  - the test-only status-changing helpers `AdvanceOrder`, `RouteCompletion` and `RouteFailure` in `internal/dispatch`, which bypass the reducer
- **Keep** `bootstrapCanonicalFromLegacy` / `synthesizeCanonicalState` as the one-time import, used only when `state.snapshot.json` is absent. Fixtures seed through it: 23 fixture `orders.json` files.
- **Replace** `l.orders` and `currentOrders()` with reads of `l.canonical`. `dispatchCandidate.Stage` becomes `state.StageNode`, or a single `legacyStageFromNode` adapter in one file.
- **`orders.json`** is written only by `writeProjectionState`.
- **Stale dispatch candidates (from the phase 18 review):** dispatch candidates are taken from an orders copy made *before* `auditOrders` removes orders in the same cycle. The result was "canonical order X missing from orders state", a system-hard failure. Once `l.orders` is replaced by canonical reads, plan dispatch from the post-audit canonical state, and add a test where audit removes an order in the same cycle that would have dispatched it.
- **`internal/snapshot/snapshot_builder.go:112`:** compare against the canonical `running`, `dispatching` and `review`, not legacy `active` and `merging`.
- **Fixture:** `orders-next-promotion-with-inflight-cook/state-02/.polaris/state/orders.json` is a mid-run seed that's now ignored. Convert it or re-record it, and explain why in the commit.

## Data structures
Types deleted only.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go test ./... && pnpm run fixtures:loop`
  - `git grep -n -E 'syncCanonical|mutateOrdersState|writeOrdersState|l\.orders\b' -- '*.go'` returns nothing
  - a new test writes a junk `orders.json` mid-run and asserts canonical state is unchanged, and that the file is overwritten on the next projection
- **Runtime:** run one full order through the loop in a temp repo.
