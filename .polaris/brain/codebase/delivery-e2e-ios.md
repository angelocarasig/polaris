Back to [[archive/plans/120-delivery-model/phase-54-e2e-ios-linear]]

# Delivery E2E Gate B: Linear and iOS (Plan 120 Phase 54)

**Status: GATE PASSED** on 2026-11-29 across 5 live runs. An independent review checked every step against GitHub, Linear, the ledger, the logs and simctl.

## Setup

- **Repo:** private copy `angelocarasig/aletheia-polaris-test` (forking is disabled on `aletheia-ios`), cloned at `~/Repositories/aletheia-polaris-test`. Pushes to `upstream` are disabled.
- **Linear:** team `ALE`, with the added Merging and Rework states and the `polaris` label.
- **`.polaris/config.toml`:**
  - `[tracker.linear]`
  - `[github]`
  - `[proof.ios]`: project `Aletheia.xcodeproj`, scheme `Aletheia`, `bundle_id` `moe.aletheia`, Golden simulator, ad-hoc signing
  - `[polling] interval = "15s"`
  - `max_concurrency = 2`
- **Skills:** the library by absolute path, instead of `polaris skills install`.
- **AXe flows:** `settings-tracking` and `settings-storage`. Both open Settings from Home and filter with the search field. No screen reachable on a fresh install has explicit accessibility identifiers, so the flows tap by label and value.
- **Issues:**
  - **A:** [ALE-7](https://linear.app/aletheia-reader/issue/ALE-7), reword the Tracking subtitle. Created from the Polaris New issue control.
  - **B:** [ALE-8](https://linear.app/aletheia-reader/issue/ALE-8), archivebox icon for the Storage row. Created through the Linear API, outside Polaris.
- **Linear team automation:** ALE has Linear's GitHub automation on (`review → In Review`, `merge → Done`). It moves an issue to In Review as soon as Polaris links the draft PR, which hides Polaris's own rule of In Review only after publish. A reviewer could then move a draft, unproved issue to Merging. Turn this automation off for Polaris teams.

## Results so far

| Step | Result | Evidence |
|---|---|---|
| 1. A from the Polaris dialog, B from Linear. Both claimed (In Progress), with draft PRs and one workpad comment each. The marker survives updates | Pass | PRs [#1](https://github.com/angelocarasig/aletheia-polaris-test/pull/1) and [#2](https://github.com/angelocarasig/aletheia-polaris-test/pull/2). Each issue has exactly 1 comment containing `<!-- polaris:workpad -->` after several updates, so Linear keeps HTML comments |
| 2. A's PR has a playable demo video, at least 2 screenshots, an xcresult tests table and docs notes; Linear In Review | Pass | The PR #1 body has a GitHub-hosted video, 2 screenshots, tests (1443 passed, 0 failed, 8 skipped, from xcresult), docs and quality, all stamped `b2ae958`. Polaris issued In Review only after the publish (ledger `event-65`). Linear had already moved the issue there when the draft PR was linked, through the team's GitHub automation (see Setup). The workpad Proof list pairs each upload with its title (the deferred phase 34 `UploadedLinks` check) |
| 3. Rework in Linear with a PR line comment, then round 2 with a fresh video | Pass | `revise` shortened the subtitle and replied in the thread (`<!-- polaris:reply -->`), and a fresh iOS proof round ran. After the bug 5 fix and a restart, the PR #1 body showed round-1 proof (new video, screenshots, tests, docs and quality), all stamped `d44890e`. It was republished as "Review round 2" after the land bounce in step 4. Linear went back to In Review |
| 4. Approve from the Polaris board, then land squash-merges and Linear goes to Done | Pass | The first approve reached land, which refused with `unaddressed_comments` (see Notes). After the reviewer resolved the thread and approved again, Linear went In Review → Merging → Done, and PR #1 merged as the single line `feat: name supported services in the tracking row subtitle`, with no body and no attribution. Polaris's `done` transition ran, though Linear's `merge → Done` automation would have done the same |
| 5. B rebases onto the moved main and re-proves with a new video stamped with the new SHA | Pass | `pr_merged` on A triggered B's rebase. It conflicted, so `resolve` ran and registered a note stamped `4f8aeae`. verify-ios, test-proof (1443 passed), docs and quality then re-ran, and the PR #2 body shows a new video and screenshots, all stamped with the new head `49aa74b`. Linear is In Review |
| 6. No `polaris-*` simulator clones left behind | Pass | `xcrun simctl list devices` shows 0 |

## Bugs found and fixed

1. **Simulator builds were unsigned** (`CODE_SIGNING_ALLOWED=NO`). Aletheia's App Group entitlement then crashed the app on launch, and the XCTest host with it.
   - **Fix:** ad-hoc signing by default, with `[proof.ios] signing = "adhoc" | "none"`.
2. **`gh --attach` rejects alt text on a video** ("cannot set alt text on video"), so every `publish_pr` with a demo failed.
   - **Fix:** videos are attached by bare path.
3. **Agent commits carried AI attribution** (`Co-Authored-By: Claude …`). That's against the user's policy, which is one-line `type: subject` messages with no trailers and no AI mentions.
   - **Fix:** a new `ai-attribution` library skill (the user's template), the preamble rule, and a mechanical message-only sanitizer at stage end and before rebase pushes. Polaris's own commits use `chore: <stage> stage for <order>`, and land squash-merges with a validated one-line subject and an empty body. See [[codebase/commit-attribution-sanitizing]].
   - **Verified live:** after the rework round, every commit on PR #1 is one line with no `Co-Authored-By`.
4. **Agent `gh` calls resolved to the real upstream repo**, because the clone has an `upstream` remote and `gh` prefers it. They 404'd, and nothing was written upstream (checked: no comments, issues, PRs or branches).
   - **Fix:** agent sessions get `GH_REPO` when delivery is on, and skills use `repos/$GH_REPO/...`. See [[codebase/agent-gh-calls-use-gh-repo]].
5. **The Linear rate limit locked Polaris out for about an hour** after about 40 minutes with two orders at a 15s poll. Effect retries ignored `RetryAt`, and a stuck tracker effect blocked the order's GitHub `publish_pr`.
   - **Root cause:** every 1s loop cycle called `ListEligible`, about 3,600 requests an hour against Linear's 2,500.
   - **Fix:**
     - `ListEligible` is cached for the poll interval.
     - Tracker backoffs defer the effect to `RetryAt` without spending an attempt.
     - Tracker and delivery effects run in separate per-order lanes.
     - Smaller queries and a workpad cache.
     - The estimate is now about 500 requests an hour. See [[codebase/linear-request-budget]].
   - **Verified live:** after the restart, the stuck round-1 `publish_pr` ran at once.

## Notes

- **Land refuses while a review thread is unresolved,** even when `revise` has replied to it. The reviewer resolves the thread before approving. This is by design (a reply isn't agreement), but the review page doesn't show why the approval bounced, beyond the order going back to In Review. Possible follow-up: surface `unaddressed_comments` on the review page.
- **The review header badge read `REWORK`** for an order that was In Review in round 1. It seems to show the previous round's outcome. This is a possible UI follow-up.
- **Agents still write scoped subjects** (`feat(settings):`, `docs(brain):`) on both PRs, against the one-line `type: subject` policy. The sanitizer strips attribution but never rewords, and the land merge subject was correct. Follow-up: stronger skill guidance, or flag non-conforming subjects as a loop event.
- **Not exercised:** B's land (PR #2 was left open), and a long stretch without hitting the rate limit after the bug 5 fix.
- **The resolve stage's quality note keeps the stamp of the rebase it describes** (`4f8aeae` on PR #2), while all the other proof carries the new head.

- `revise`'s reply cited the pre-rewrite SHA `6a07ab4`. The commit itself was clean; its SHA changed because older commits below it still carried attribution from before fix 3. Clean commits keep their SHA, so this was a one-time effect.
- Commits made before fix 3 keep their scoped or capitalised first lines (for example `feat(settings): …`). The sanitizer strips attribution but never rewords a first line.
