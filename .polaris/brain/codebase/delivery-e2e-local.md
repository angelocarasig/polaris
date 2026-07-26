Back to [[archive/plans/120-delivery-model/phase-53-e2e-local]]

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
6. **A land session raced the order's cleanup after `pr_merged`.** Order 3's worktree was removed at the merge, so the still-running land session's exit logged `stage.failed` and `order.failed` ("worktree 3 not found") on a completed order. **Fixed:** `pr_merged` stops the order's session, and late results for terminal orders are dropped. Polaris also writes the land coverage baseline itself on `pr_merged`. Verified in run 2.
7. **Adopted or orphaned attempts were never finalized.** They stayed `running` inside terminal stages (order 1's adopted land attempt, and order 3's land). **Fixed:** every terminal path settles all live attempts of the stage. `state.Validate` now rejects a live attempt in a terminal stage, but it runs only in tests, not when state loads, so old snapshots with stuck attempts still load. Verified in run 2.
8. **The tracker flapped after a close.** Order 4 went `cancelled` → `in_review` → `cancelled`, because a queued `tracker_transition{in_review}` from before the close ran after it. The ledger showed the `in_review` was actually *planned* after the close, by a `publish_pr` that finished late. **Fixed:** `pr_published` plans no In Review while a review action stands, and a rebase after a close keeps the order out of re-prove. **Not reproduced live:** in run 2 the close came after In Review had already applied. Covered by `TestReviewCloseThenLatePublishPlansOnlyCancelled` and `TestRebaseAfterCloseKeepsOrderInReview`.

Two further hardening commits came from reviewing fix 5: `2716d861` (messages queued during a Claude turn are joined, not overwritten) and `129280a7` (a scheduler wake is kept until its send succeeds).

Fixes 2 and 4 weren't re-verified live in run 1. The restart log from before fix 2 also lacks the scaffold message, and order 1 still shows `last_land_error` from before fix 4. The `merged_untested_head` label hasn't been seen live.

## Run 2: re-checks after fixes 1–8

Polaris was rebuilt with all eight fixes, and two issues were filed through `issue-create`. A CI workflow was added to the sandbox: `go test`, plus a `policy` job that fails any PR whose title contains `[ci-fail]`.

| Check | Result | Evidence |
|---|---|---|
| Phase 41 CI-failure land | Pass | [#6](https://github.com/angelocarasig/polaris-sandbox/pull/6): `policy` failed and `test` passed. `land` reported `ci_failed`, so the order went back to review with `LastLandError=ci_failed`. Not merged |
| Step 7, a merge after a crash restart | Pass | [#5](https://github.com/angelocarasig/polaris-sandbox/pull/5): the land was refused once (an unresolved thread), then the thread was resolved and the PR re-approved. `kill -9` of Polaris at 11:31:22 while the PR was OPEN, and a restart at 11:31:24. The adopted land session merged `80b3112` at 11:31:26, so there was one merge. Polaris completed the order through the poller's `pr_merged` (11:31:43), not through the land's `merged` report. The land stage that merged is recorded as `skipped`, because `pr_merged` stops the session (fix 6) |
| Fix 4: a retried land clears the error | Pass | Order 5 ended `completed` with `last_land_error` empty |
| Fix 6: no late failure after the merge | Pass | No `stage.failed`/`order.failed` and no "worktree not found" for order 5 |
| Fix 7: every attempt settled | Pass | Order 5's attempts are all settled: the first land's attempt ended `failed`, and the second land's attempt and its `adopted-…` attempt ended `cancelled`. Only the two stuck attempts from run 1 remain (the fix doesn't heal old state) |
| Baseline written on merge | Pass | `state/proof-baseline/80b3112….json` |
| Fix 8 sanity check: no tracker flap on close | Pass (the race itself wasn't reproduced) | Order 6: `in_review` at 11:33:59, then `cancelled` at 11:34:05 and again at 11:34:12 (the second from the poller's `pr_closed`). No `in_review` after the close. PR closed, branch deleted |
| Close refused outside review | Pass | A close while order 6 was re-proving got a failure-state ack: `order "6" not in review (status active)` |
| Parked stage, then Advance | Pass | Order 6's `quality` raised a blocking finding (raw invisible Unicode in test literals). It was parked with that note, and `advance` returned the order to review |
| `main` moved, so order 6 rebased, conflicted and resolved | Pass | Order 5's merge moved main, order 6 resolved, and its proof was redone |

## Deferred or not exercised

- **Phase 33 "Rework set while the PR read fails waits":** not reproducible live; covered by `TestExternalSyncReworkWaitsForPRRead`.
- **Phase 34 video and `UploadedLinks`:** no video in a Go repo; checked at gate 54.

Also fixed: when a stage's rebase leaves no commits of its own, the order is closed as "landed upstream", the same way `rebase_order` already handled it.

## Cost

Session cost shown in the UI was about $3 by the end of run 1's first restart; the full runs cost more. All sessions were `claude` with Opus or Sonnet 5.5.

All times in this note are local (+11:00).

## Cleanup

Leave the sandbox repo in place for later runs. PRs #1–#6 are merged or closed, and no order branches remain.

## Verdict

GATE PASSED. This was the second independent review, after a first review returned NOT PASSED. That first review found three unrecorded bugs (6–8) and an overclaimed restart step, and both were then fixed and re-run.
