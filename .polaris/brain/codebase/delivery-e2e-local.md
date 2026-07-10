Back to [[plans/120-delivery-model/phase-53-e2e-local]]

# Delivery E2E Gate A: Local Tracker on a Go Repo (Plan 120 Phase 53)

The first live run of the delivery model with real Claude agents and real GitHub, on 2026-11-29.

- **Sandbox:** private `angelocarasig/polaris-sandbox`, a small Go module (`textutil`).
- **Setup:** local tracker (`.polaris/todos.md`), supervised mode, `[polling] interval = "15s"`. Skills come from `polaris/library/skills` by absolute path, so nothing was installed into `~`.
- **How it was driven:** I drove the scenario through the same `/api/control` requests the UI buttons send, and took screenshots of the live UI with headless Chromium.

## Scenario results

| Step | Result | Evidence |
|---|---|---|
| 1. Two items, both claimed in one poll, both get draft PRs | Pass | Draft PRs [#1](https://github.com/angelocarasig/polaris-sandbox/pull/1) and [#2](https://github.com/angelocarasig/polaris-sandbox/pull/2) |
| 2. Progress visible in `tracker-local.json`, PR commits, board and workpad | Pass | `in_progress` on claim (orders dispatched 50ms apart); one commit for each stage that changed code. Proof stages don't commit, so PR #1 has 2 commits (execute, revise) and PR #2 has 1 |
| 3. A reaches review: tests table (`go test -json`), docs and quality notes, each stamped with the head SHA; UI matches | Pass | PR #1 body, all stamped `115351a`. The screenshot shows the matching [review page for order 2 (B)](delivery-e2e-local/review-2-conversation.png) |
| 4. Request changes with a GitHub line comment; `revise` fixes it, replies in the thread; proof refreshes; the second review round is in review | Pass | Fix `115351a`; reply carries `<!-- polaris:reply -->`; the order went to round index 1 (the second round); round-0 proof marked superseded |
| 5. Approve; `land` squash-merges; A completes | Pass | The first land refused on the unresolved thread (`unaddressed_comments`) and the order went back to review, which covers the phase 41 land-failure check. After the thread was resolved and the PR re-approved, PR #1 merged as `c5b29c6`. The todo was ticked and the branch deleted |
| 6. B is rebased when main moves, its proof redone, and it's back in review | Pass | A clean rebase onto `c5b29c6`; proof stamped `6b6b994` |
| 7. Restart Polaris after `land` starts and before the merge: one PR, one merge, no duplicate effects | Partial (run 1) | `kill -9` of `polaris start` during land; the restart adopted the land session (`adopted-…` attempt). But that land was the one that refused (`unaddressed_comments`), so a merge after adoption wasn't tested. The adopted attempt was also left `running` (bug 7). Re-run below |
| Phase 35/41: a conflicting main commit makes `resolve` run, then fresh proof; `resolve`'s note isn't superseded | Pass | An add/add conflict on `truncate.go`; the PR stayed mergeable |
| Phase 33: a PR closed on GitHub cancels the order and deletes its branch | Pass | PR #2 closed; order `cancelled`, tracker `cancelled`, remote branch gone |
| Phase 51: New issue control files an issue that gets scheduled | Pass after fix 5 | Item 3 created via `issue-create`, then delivered as [#3](https://github.com/angelocarasig/polaris-sandbox/pull/3), merged `ff9beb6` |
| Phase 45: Close from the review header | Pass | Order 4 closed via `review-close`: PR #4 closed, branch deleted, tracker `cancelled` |
| Phase 34: video plays inline and `UploadedLinks` pairs titles | Deferred | No video in a Go repo; checked at gate 54 (iOS) |

![Board during the run](delivery-e2e-local/board.png)

## Bugs found and fixed

1. **Stale `Delivery.BaseSHA` after an agent rebases.**
   - **Symptom:** after `resolve` (or land's rebase) rebased onto a newer main, the review diff `BaseSHA...HEAD` included main's own changes. Polaris showed `truncate.go` as added (+17); GitHub showed it modified (+10 −6).
   - **Fix:** the loop sends `base_sha` = `merge-base HEAD <remote>/<base>`, forward-only, on stage completion and on a failed land. It relies on the agents' `git fetch <remote> <base>` updating the remote-tracking ref, which git has done since 1.8.4.
   - **Re-verified live:** order 3's resolve moved its base to `1d0fee4`, and the Polaris diff matched GitHub.
2. **`polaris start` printed "Created .polaris/ …" on an existing project.**
   - **Fix:** it now reports only the paths it actually created.
   - **Re-verified live:** no message on restart.
3. **The PR Summary showed the scheduler's mechanics** ("sonnet execute per cheapest-mode").
   - **Fix:** the schedule skill now writes `rationale` as a summary for the reviewer.
   - **Re-verified live:** order 3's rationale reads as a summary.
4. **The Done card showed "LAND FAILED"** after a retried land succeeded.
   - **Fix:** `LastLandError` is cleared on approve and on merge. `merged_untested_head` gets its own warning label.
5. **New backlog items weren't scheduled while a scheduler session was alive.**
   - **Symptom:** the scheduler's turn ends but its stream-json session stays open, so the `schedule` stage stays `running` and nothing tells it the brief changed.
   - **Fix:** `wakeIdleScheduler` sends the idle scheduler a `[brief_changed]` turn when backlog items without orders appear. It waits 5s for changes to settle and never interrupts a running turn. See [[codebase/persistent-scheduler-wakes-on-backlog-change]].
   - **Re-verified live:** issue 4 was filed while the scheduler was idle (23:56:59). The same session took a second turn about 5s later (23:57:04), and its orders were promoted at 23:57:12, with no restart.
6. **A land session raced the order's cleanup after `pr_merged`.** Order 3's worktree was removed at the merge, so the still-running land session's exit logged `stage.failed` and `order.failed` ("worktree 3 not found") on a completed order. Fix pending.
7. **Adopted or orphaned attempts were never finalized.** They stayed `running` inside terminal stages (order 1's adopted land attempt, and order 3's land). Fix pending.
8. **The tracker flapped after a close.** Order 4 went `cancelled` → `in_review` → `cancelled`, because a queued `tracker_transition{in_review}` from before the close ran after it. Fix pending.

Fixes 2 and 4 weren't re-verified live in run 1. The restart log from before fix 2 also lacks the scaffold message, and order 1 still shows `last_land_error` from before fix 4. The `merged_untested_head` label hasn't been seen live.

## Deferred or not exercised

- **Phase 41 CI-failure land:** the sandbox had no CI, so `unaddressed_comments` stood in for it. Re-run planned with a workflow added.
- **Phase 33 "Rework set while the PR read fails waits":** not reproducible live; covered by `TestExternalSyncReworkWaitsForPRRead`.
- **Phase 34 video and `UploadedLinks`:** no video in a Go repo; checked at gate 54.

Also fixed: when a stage's rebase leaves no commits of its own, the order is closed as "landed upstream", the same way `rebase_order` already handled it.

## Cost

Session cost shown in the UI: about $3 for runs 1–2, plus run 3. All sessions were `claude` with Opus or Sonnet 5.5.

## Cleanup

Leave the sandbox repo in place for later runs. PRs #1–#3 are merged or closed; no branches remain.
