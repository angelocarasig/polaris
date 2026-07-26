Back to [[plans/120-delivery-model/overview]]

# Phase 35 — Reacting When `main` Moves

**Depends on:** 33, 34. **Lane:** E3.

## Goal
When `main` advances, every other open order catches up with it.

**Rule:** after any rebase of an order that already has proof, the proof stages run again. **You never review out-of-date proof.**

## Changes
- **Detecting the move:**
  - every poll, the poller runs `RemoteHead(base)`
  - the reducer saves a new top-level `state.MainHeadSHA` and accepts `main_advanced{new_base_sha}`, ignoring a SHA it has already seen
  - the loop emits `main_advanced` after applying `pr_merged` and the SHA differs
- **Reactions:**

  | Order state | Reaction |
  |---|---|
  | `in_review` | `rebase_order` effect |
  | `active` with a stage running | Set `Delivery.SyncPending`. `PlanDispatches` skips orders with `SyncPending`, and `stage_completed` on such an order emits `rebase_order`. `rebase_completed` clears the flag, so dispatch continues. |
  | `active` between stages | `rebase_order` effect before the next dispatch |
  | `landing` | Nothing; `land` rebases itself |
  | Queued, no branch yet | Nothing; it starts from the new `main` |
- **New `loop/rebase.go`:** the effect handler runs `git fetch`, then `git rebase <remote>/<base>` in the order's worktree, recreating the worktree from the branch if it was cleaned up. It produces:
  - **`rebase_completed{order_id, base_sha, head_sha}`:** push with lease. The reducer sets `BaseSHA` and `HeadSHA` and clears `SyncPending`. If the order was `in_review`, it adds clones of the proof stages and becomes `active`, so it returns to review with fresh proof.
  - **`rebase_conflicted{order_id}`:** `git rebase --abort`, then the reducer adds `resolve` plus clones of the proof stages (`SynthesizeResolve`, phase 24) and the order becomes `active`.
- **Unblocking:** issues whose `BlockedBy` is now done drop their blockers on the next sync, because phase 30 filters on the blocker's state, and they become eligible on their own.
- **`internal/ingest/types.go`:** register `main_advanced`, `rebase_completed` and `rebase_conflicted`.

## Data structures
`state.MainHeadSHA`. `Delivery.SyncPending` comes from phase 21.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - reducer tests for each state in the table
  - rebase handler tests on temp repos: a clean rebase, a conflict, and the worktree already cleaned up
  - an `in_review` order goes `in_review` → `active` (new proof stages) → `in_review`

  `resolve` doesn't exist until phase 41, so tests use a fake skill.
- **Runtime:** needs P2. Two orders touch the same file. Land the first by hand: the second is rebased or resolved, its proof is redone with the new SHA, and it's back in review.
