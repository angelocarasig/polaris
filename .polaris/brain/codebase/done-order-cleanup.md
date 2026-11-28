# Done Order Cleanup

Once an order is done (completed or cancelled: PR merged, issue Done or Cancelled, review-close, skip), `loop/order_cleanup.go` removes what it left. It runs in the startup reconcile, for orders that went done while no loop ran, and each cycle, once nothing of the order runs: no stage or driver session, no agent session (live, retiring or waiting to resume), no lease, and its `delete_branch` effect settled. A failed order is not done and is never touched.

Worktrees and branches go on the loop's goroutine through `WorktreeManager`; simulators, files and the remote branch go off it while the loop runs (`cleanups.async`, set by `Run`), inline otherwise, so tests see them at once. At most 2 cleanups run at a time. Each step logs what it removed (`order cleanup removed`); a failure is a warning (and so a `loop.ndjson` record) and does not stop the other steps.

## Removed

- **Worktrees:** the order's own and every `<order-worktree>--<agent>`, from state or on disk, with `Cleanup(Force, KeepBranch)`.
- **Branches:** once a PR was raised (merged or closed): every sub-branch `<order-branch>--<agent>` and the order branch. With no PR (held, then marked Done): only sub-branches whose commits are all, by patch (`git cherry`, `PatchesLanded`), on the order branch or main; the order branch is the only copy and stays.
- **Remote branch:** for a merged PR, `DeleteRemoteBranch`, unless `PRForBranch` finds another open PR with it as head.
- **Simulators:** leases are already released by the reducer (`reclaimSimLeases`). The cleanup takes over clones the loop still meant to delete, plus any listed simulator named exactly `polaris-<projhash>-<order>-<holder>` for the order's agents and stage task keys, plus every UDID its `loop.ndjson` `sim-cloned` records name. `Simctl.Delete` removes `~/Library/Developer/CoreSimulator/Devices/<udid>` when simctl leaves it (UDID-shaped names only). A simulator renamed since, or held by a lease, is skipped.
- **Files:** every `agents/*/scratch` and `stages/*/scratch` (jobs, logs, DerivedData), build output elsewhere in an agent folder (`DerivedData`, `dd`, `Build`, `.build`, `SourcePackages`, `node_modules`, `*.xcresult`, `*.xcarchive`), the skills' work dirs `state/{derived,profile,pilot,test-proof}/<order>`, and `state/proof/<order>/derived`.

## Kept

- `orders/<order>/`: `log.md`, `loop.ndjson`, `enforce.ndjson`, `verify.sh`, `plan.md`, `corrections.md`, `watch.json`.
- Every agent's folder outside scratch: `brief.md`, `instructions*.md`, `report.md` and other notes it wrote (reviews, audits, perf notes).
- `sessions/` (the timeline reads them), `state/proof/<order>` (the PR links to it), `state/land/<order>` (small; the land baseline reads it at merge).
- A worktree with uncommitted changes, and its branch, when no PR holds the work.

## Record

`orders/<order>/cleanup.json` holds what was removed, kept and failed. With no failure it ends the cleanup, unless the order ran again after it (a requeued cancelled order). A failed cleanup is tried again after 10 minutes. When anything was removed or kept, `log.md` gets a `polaris: cleaned up the done order: ...` line and `loop.ndjson` a `cleaned-up` record, which the timeline lists under loop events, outside the order's window.

Tests: `loop/order_cleanup_test.go`, `TestPatchesLandedComparesPatchesNotSHAs`, `TestDeleteRemovesTheLeftoverDataFolder`.

See [[codebase/simulator-namespace-is-shared-across-projects]], [[codebase/session-scratch-and-blocking-sim-acquire]], [[codebase/a-held-pr-keeps-the-order-off-github]], [[codebase/worktree-prune-patch-equivalence]].
Back to [[index]]
