Back to [[plans/120-delivery-model/overview]]

# Phase 3 — Remove Stage Groups

**Depends on:** 2 (both touch `internal/schemadoc`). **Lane:** 2.

## Goal
Delete the stage `group` field.

**Why:**
- It's documented as "run in parallel", but dispatch never reads it. `PlanDispatches` takes the first pending stage per order, and `OrderBusyIndex` allows one busy stage per order (`internal/dispatch/dispatch.go:97`).
- The delivery model makes stages sequential by design.

**Phase-size exception:** this is a mechanical removal across more than 3 files. The compiler and tests check it, and it has one purpose.

## Changes
Remove `Group` and everything that reads, writes or copies it:
- **Order types:** `internal/orderx/types.go` (the field, `CurrentGroup` and `StagesInGroup`) and `internal/orderx/compact.go`.
- **State, projection and snapshot:**
  - `internal/state/state.go:114`
  - `internal/projection/types.go:55`, `internal/projection/projection.go:210,364`, `internal/projection/delta.go:180-181`
  - `internal/snapshot/types.go:102`, `internal/snapshot/snapshot_builder.go:107`
- **Legacy mirror:** `loop/canonical_checkpoint.go:138,292,329`.
- **Schema docs:** `internal/schemadoc/specs.go:101,105`.
- **UI:**
  - `ui/src/client/generated-types.ts:114`: hand-edit it, because tygo isn't installed. Phase 43 adds the tool.
  - `ui/src/components/StageRail.tsx:24`: drop `:${stage.group ?? "none"}` from the React key.
- **Tests:**
  - `internal/snapshot/fixture_test.go`
  - `internal/integration/resilience_test.go`
  - `internal/dispatch/dispatch_test.go`
  - `internal/orderx/compact_test.go`
  - `internal/state/state_test.go`
  - `internal/projection/projection_test.go`

`ParseOrdersStrict` (`orders.go:38`) and `ParseCompactOrders` (`compact.go:45`) reject unknown fields. After this phase a stray `group` is a **parse error** that the scheduler sees, and that's intended. Skill examples are fixed in phase 42 and the docs in phase 52.

## Data structures
`Stage` loses one field. No new types.

## Routing
Implementation · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:**
  - `go build ./... && go test ./...`
  - `pnpm --filter polaris-ui typecheck && pnpm --filter polaris-ui test`
  - `git grep -n -E '\.Group\b|CurrentGroup|StagesInGroup' -- '*.go'` returns nothing
  - a new test asserts that `ParseCompactOrders` on `{"orders":[{"id":"a","stages":[{"do":"x","group":1}]}]}` errors, mentioning `group`
- **Runtime:** `pnpm run fixtures:loop` is unchanged (no fixture contains `"group"`).
