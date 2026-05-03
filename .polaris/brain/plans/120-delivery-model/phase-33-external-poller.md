Back to [[plans/120-delivery-model/overview]]

# Phase 33 — External Poller

**Depends on:** 24, 26, 29, 30, 31, 32. **Lane:** E3 (33 → 34 → 35 run serially, since all of them edit the reducer or `loop/`).

## Goal
Turn tracker and GitHub state into reducer events, once each, including anything missed while Polaris was down. In auto mode, approve orders that reach review automatically.

## Changes
- **`config`:** add `[polling] interval = "30s"`, parsed with `time.ParseDuration` in `normalizeParsedValues`. Anything under 5s is raised to 5s, with a `config_value_normalized` diagnostic. The loop's own 1s cycle tick (`loop/util.go:84`) is unchanged.
- **New `loop/external_sync.go`:**
  - a goroutine polls every interval, for each non-terminal order that has a `TrackerRef` (set by phase 31) or a PR
  - it skips tracker calls while `ErrRateLimited` is active, and stays within GitHub's 5,000 requests per hour (one `ViewPR` per order with a PR)
  - observations go over a channel, drained in `runCycleMaintenance` (`loop/loop.go:574-595`) like phase 20's effect results, and the loop is woken with `enqueueRuntimeCycle(cycleTrigger)`
  - **startup:** poll synchronously once, before the `select` loop at `loop.go:367`
- **The mapping is a pure function** of (order, observation, mode) to events:

  | Observation | Event |
  |---|---|
  | Order `in_review` and `mode.CanAutoApprove(mode)` (phase 26) **and `Delivery.LastLandError` is empty or `conflict`** | `review_approved_external` (auto mode, no tracker needed). A round that a land failure reopened for another reason (`ci_failed`, `unaddressed_comments`, unknown) waits for a human, so a repeated CI failure can't loop in auto mode (from the phase 24 review). A conflict was fixed by `resolve` plus fresh proof, so it can auto-approve. In this phase, make `review_rework_external` clear `LastLandError`, and add a test for each case. |
  | Issue `merging` **changed after** `ReviewRequestedAt`, order `in_review` | `review_approved_external` |
  | Issue `rework` **changed after** `ReviewRequestedAt`, order `in_review` | `review_rework_external`, with the feedback summary |
  | PR merged | `pr_merged` |
  | PR closed without merge | `pr_closed` |
  | Issue cancelled | `issue_cancelled_external` (the reducer emits the PR close itself; the poller never emits effects) |
  | PR draft flag changed | `pr_updated` (draft only; the poller never sets `HeadSHA`) |

  - **Live cooks (from the phase 23 review):** the reducer marks an `active` order's stages cancelled on `pr_closed` or `issue_cancelled_external`, but nothing stops a cook that is still running. After applying either event, kill the order's live sessions the way the `order_cancelled` control path does, and add a test where a PR is closed mid-cook.

  - **"Changed after":** compare `Issue.StateChangedAt` with `Delivery.ReviewRequestedAt`.
    - **Local tracker:** from `tracker-local.json` `changed_at` (phase 29).
    - **Linear:** from `stateHistory`: the current span's `startedAt` (`IssueStateSpan{startedAt: DateTime!, endedAt, state, stateId}`). The phase 30 review checked this against the schema. Don't use `history(first: 1)`: it returns the latest history entry of any kind, so `toState` may be null. Fill `Issue.StateChangedAt` in the phase 30 Linear tracker's issue query.
  - **Feedback for rework:** PR issue comments, review bodies and line comments where `created_at > ReviewRequestedAt`, leaving out anything containing `<!-- polaris` (the PR author and Polaris use the same account). Summarise them to 700 characters or fewer, so the whole `extra_prompt` fits in 1000 (phase 24); `revise` re-reads the full text.
- **Duplicate observations** are caught by the reducer's state checks (phase 24): the round and the status must match.

## Data structures
`ExternalObservation{OrderID, Issue *tracker.Issue, PR *github.PRState, Feedback []string, ObservedAt}`.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:** table tests for the mapping function:
  - a duplicate observation
  - a stale Rework (changed before `ReviewRequestedAt`) is ignored
  - an approval after a land failure is ignored until the issue moves again
  - a merged PR seen while the order is `active` is ignored
  - a cancelled issue, with and without a PR
  - auto mode approves, supervised mode doesn't
  - feedback filtering by time and marker

  Plus a loop test with a fake tracker and GitHub (`TrackerRef` set by hand): flip states and check that each event applies exactly once.
- **Runtime:** needs a PR to exist, so it's **deferred to phase 34's runtime check and gate 53**. Restart recovery is covered there: merge a PR by hand while Polaris is stopped, and it completes during the startup poll.
