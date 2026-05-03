Back to [[plans/120-delivery-model/overview]]

# Phase 25 — One Worktree and Branch per Order

**Depends on:** 19, 23. **Lane:** C3.

## Goal
All of an order's stages run in one worktree, on the order's branch. The branch survives until the order reaches a terminal state. Each stage ends with a commit, and nothing merges into `main`.

**Verified:**
- `Create` always runs `-b name`, falling back only to an existing branch of the same name (`worktree/commands.go:40,46`)
- `Cleanup` always deletes the branch (`commands_cleanup.go:31,56,90-97`)
- worktrees are named per stage: `cookBaseName(order, stageIndex, task)` (`loop/util.go:59`)
- `worktreeResumeContext` (`util.go:138`) would tell stage 2 it's "resuming"

## Changes
- **Land failure isn't an order failure (from the phase 24 review):** `loop/cook_completion.go` `failStage` still calls `recordStageFailure` (SSE `order_failed`, `lastLoopFailure`), `classifyOrderHard` and `cleanupCookWorktree` for a failed `land` stage. The reducer has already sent the order back to `in_review` or `active`. Skip all three while the canonical order is non-terminal after the failure, or the shared order worktree is deleted. Add a test.
- **`worktree/commands.go`** and **`worktree/commands_cleanup.go`:** add `CreateOpts.Branch` (default: the worktree name) and `CleanupOpts.KeepBranch`.
- **`loop/cook_spawn.go`:**
  - the worktree name is `shellx.SanitizeToken(orderID)`
  - the branch is the slug of `Delivery.TrackerRef.Key` plus a title slug when there's a tracker ref, otherwise `polaris/<orderID>-<title-slug>`; lowercase `[a-z0-9-/]`, dashes collapsed, at most 60 characters
  - on first dispatch, emit **`order_branch_created`** `{order_id, branch, base_sha}`, which sets `Delivery`
  - delivery orders force `runtime = process` (sprites and cursor aren't supported)
  - schedule orders run in `projectDir` (`schedule.go:~163`) and get no `Delivery`
  - resume hints only when the attempt number is above 0
  - **routing defaults at dispatch:** a stage with an empty `provider` or `model` gets them from `[routing.defaults]` when it's dispatched. That's needed because phase 16 removed the per-cycle defaults pass, and stages added by the reducer (`revise`, `land`, `resolve`, cloned proof stages) carry none.
- **`loop/cook_completion.go`:**
  - after a successful stage, if the worktree is dirty, run `git add -A && git commit -m "polaris(<order>): <task_key>"`. Always put the branch's current `head_sha` in the `stage_completed` payload, even when there's nothing new to commit. The reducer (phase 23) stores it as `Delivery.HeadSHA`.
  - remove the per-stage supervised review parking (`:133-141`); the only review is the order-level one from phase 23
- **`loop/cook_failure.go:41` (`cleanupCookWorktree`), `control_review.go:90` and `cook_spawn.go:203`:** every cleanup of a non-terminal order uses `KeepBranch`.
- **`internal/ingest/types.go`** and **reducer:** register and handle `order_branch_created`.

## Data structures
None new. `Delivery.Branch`, `BaseSHA` and `HeadSHA` come from phase 21.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - a loop test with fake deps: a 3-stage order produces one worktree, one branch and 3 commits, and `main` doesn't move
  - a failed stage keeps the branch
  - an order whose stages make no changes (`HeadSHA == BaseSHA`) completes normally, without review
  - a reducer-added stage with no provider or model gets the routing defaults at dispatch
  - the `supervised-merge-gate-parks-pending-review` fixture is re-recorded to the new behaviour (explained in the commit)
- **Runtime:** in a temp repo with a real two-stage order, `git log <branch>` shows both stage commits, `main` is unchanged, and the order ends `in_review`.
