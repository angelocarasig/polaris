Back to [[plans/120-delivery-model/overview]]

# Phase 26 — Retire the Loop's Local Merge Path

**Depends on:** 25. **Lane:** C3.

## Goal
Delete the loop's per-stage local merge machinery. **Keep** `worktree.App.Merge`, the merge lock and the `polaris worktree merge` CLI (`cmd_worktree.go:16`): the `execute` and `worktree` skills use them, and so do implementation subagents.

This opens a declared breakage window. Delivery orders end `in_review`, and nothing publishes or lands them until phases 34 and 41.

## Changes
**Already done by phase 25** (its review): `controlMerge` already commits and completes without merging, and completion never merges. So the line references below are out of date; find targets by symbol name.
- **Now unreachable:** `completeWithMerge`, `worktreeHasChanges`, `mergeCookWorktree`, the merge queue, `handleMergeError`, and legacy `requeueStaleMerge` (the last caller of `worktree.Merge`).
- **Fixtures to rename or re-purpose:** `adopted-session-merge-conflict-parks` and `adopted-session-merge-error-does-not-crash` no longer test what their names say.
- **Loop-control orders** (`schedule`, `oops-bootstrap-schedule`) run in `projectDir` without delivery (phase 25 fix). Keep that path working.

Delete, together with their tests:
- **States and modes:** `StageMerging` / `StageStatusMerging`:
  - `state.go:32,183,417`, `orderx/types.go:15,66`, `dispatch.go:207`, `projection.go:409`, `snapshot_builder.go:112`
  - `canonical_checkpoint.go:217,368`, the merging references in `pending_review.go` (edit them only; phase 45 deletes the file), `reconcile.go:357-560`, the validation lists in `loop/orders.go`
  - `ui/src/client/enums.ts:9`, `StageRail.tsx:6`, `Sidebar.tsx:20,100`
- **Merge recovery:** `MergeRecoveryNode` and `.Merge` (`state.go:119,134,248,410`; `reducer.go:61-63,126,161,206-227,818-858`), and the `local|remote` modes.
- **Merge queue:**
  - `loop.go:116,179-183,391-400,583,592`
  - `merge_cycle.go`, `merger.go`
  - `loop_cycle_pipeline.go:14,384`, `control_review.go:53-72`, `cook_completion.go:187-210`
  - `Merge` and `MergeRemoteBranch` on the loop's `WorktreeManager` interface (`loop/types.go:134-137`, `loop/defaults.go:23-26`) and `fakeWorktree`
- **Events and effects:**
  - `merge_completed` and `merge_failed` (`ingest/types.go:41-42,59-60`, `reducer.go:29-30`)
  - `EffectMerge`
  - `LoopEventWorktreeMerged` and `LoopEventMergeConflict` (`event/loop_event.go`, `loop/event_payloads.go`, `mise/builder.go:302`)
- **Mode gate:** in `internal/mode/gate.go:9,30,47`, replace `CanAutoMerge` with **`CanAutoApprove(mode)`**, which is true only for `auto`. Phase 33 uses it: in auto mode, an order that reaches `in_review` is approved by Polaris without waiting for the tracker. In supervised and manual mode it waits for you. This is the default recorded in the overview.
- **Worktree package:** `worktree.App.MergeRemoteBranch`.

Also:
- **Sprites:** a `SyncResultTypeBranch` completion fails the stage with "sprites runtime is not supported for delivery orders".
- **Old snapshots:** when a snapshot loads with a stage in `merging`, that stage becomes `failed` with "local merge removed; requeue".
- **`controlMerge`:** keep it compiling as "approve the pending review, no merge" until phase 45 replaces it.
- **"Has changes"** now means `Delivery.HeadSHA != Delivery.BaseSHA`. An order with no changes, or no `Delivery`, completes through the existing `OrderCompleted` path.
- **Fixtures:** delete or re-record `adopted-session-merge-conflict-parks` and `adopted-session-merge-error-does-not-crash`, plus the `WorktreeMergeError` setup field (`loop/fixture_test.go:29,195`).
- **Tests:** update `resilience_test.go`, `loop_merge_reconcile_test.go` (delete), `integration_test.go`, `state_test.go`, `reducer_test.go`, `projection_test.go`, `ingester_test.go`.

Deletion across many files is allowed here, because the compiler checks every step.

## Data structures
Types deleted only.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go build ./... && go test ./... && pnpm run fixtures:loop && pnpm --filter polaris-ui test`
  - `git grep -n -E 'StageMerging|StageStatusMerging|MergeRecovery|mergeCookWorktree|merge_completed' -- '*.go' '*.ts' '*.tsx'` returns nothing
  - `go run . worktree merge --help` still works
- **Runtime:** a work order in a temp repo ends `in_review`, with its commits on the local order branch, and `main` untouched.
