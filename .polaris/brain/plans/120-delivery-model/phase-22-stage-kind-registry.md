Back to [[plans/120-delivery-model/overview]]

# Phase 22 — `stage_kind` Frontmatter and Task Registry

**Depends on:** 16, 21. **Lane:** C3.

## Goal
Skills that the reducer adds itself (`revise`, `land`, `resolve`) must resolve as valid stages even though they have no `schedule:` field.

**The problem (verified):**
- `taskreg.NewFromSkills` registers only skills that have `schedule:` (`internal/taskreg/registry.go:29-35`, via `skill/frontmatter.go:19 IsTaskType`).
- `orderx.isValidStageTaskType` (`internal/orderx/orders.go:236`) and `loop/order_audit.go:59` then drop any stage or order whose task type isn't registered.
- That has already caused trouble once; see `brain/codebase/schedule-order-normalized-away-when-skill-missing.md`.

## Changes
- **`skill/frontmatter.go`:**
  - add `StageKind string` (`yaml:"stage_kind,omitempty"`), with allowed values `work`, `proof`, `revise`, `land`, `resolve`
  - `IsTaskType()` stays "has `schedule:`"
  - add `IsRegistered()`: has `schedule:` **or** `stage_kind`
- **`internal/taskreg/registry.go`:** register every skill where `IsRegistered()` is true, and carry `StageKind` and `Schedulable bool` on each `TaskType`.
- **`mise/builder.go`:** `task_types` in `mise.json` lists only `Schedulable` types, so the scheduler never sees `revise`, `land` or `resolve`.
- **Stage kinds:** when orders are promoted (phase 16's `order_created`) and when the reducer adds stages (phase 24), copy the skill's `StageKind` into `StageNode.Kind`.

## Data structures
`TaskType` gains `StageKind` and `Schedulable`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - frontmatter parse tests
  - a registry test: a skill with only `stage_kind: land` is registered but not schedulable
  - `isValidStageTaskType("land")` is true when that skill exists
  - `mise` `task_types` leaves it out
- **Runtime:** with a temp skill `land/SKILL.md` that has `stage_kind: land`, `go run . skills list` shows it, and `mise.json` `task_types` doesn't.
