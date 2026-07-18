Back to [[plans/120-delivery-model/phase-54-e2e-ios-linear]]

# Delivery E2E Gate B: Linear and iOS (Plan 120 Phase 54)

**Status: in progress.** Paused at step 3, waiting for the Linear rate-limit fix and Linear's reset at 02:44Z on 2026-11-29.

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
  - **B:** [ALE-8](https://linear.app/aletheia-reader/issue/ALE-8), archivebox icon for the Storage row. Created directly in Linear.

## Results so far

| Step | Result | Evidence |
|---|---|---|
| 1. A from the Polaris dialog, B from Linear. Both claimed (In Progress), with draft PRs and one workpad comment each. The marker survives updates | Pass | PRs [#1](https://github.com/angelocarasig/aletheia-polaris-test/pull/1) and [#2](https://github.com/angelocarasig/aletheia-polaris-test/pull/2). Each issue has exactly 1 comment containing `<!-- polaris:workpad -->` after several updates, so Linear keeps HTML comments |
| 2. A's PR has a playable demo video, at least 2 screenshots, an xcresult tests table and docs notes; Linear In Review | Pass | The PR #1 body has a GitHub-hosted video, 2 screenshots, tests (1443 passed, 0 failed, 8 skipped, from xcresult), docs and quality, all stamped `b2ae958`. Linear moved to In Review after the publish. The workpad Proof list pairs each upload with its title (the deferred phase 34 `UploadedLinks` check) |
| 3. Rework in Linear with a PR line comment, then round 2 with a fresh video | Partial | `revise` shortened the subtitle and replied in the thread (`<!-- polaris:reply -->`), and a fresh iOS proof round ran. The round-1 PR body publish is stuck behind the Linear rate limit (bug 5) |
| 4–6 | Pending | |

## Bugs found and fixed

1. **Simulator builds were unsigned** (`CODE_SIGNING_ALLOWED=NO`). Aletheia's App Group entitlement then crashed the app on launch, and the XCTest host with it.
   - **Fix:** ad-hoc signing by default, with `[proof.ios] signing = "adhoc" | "none"`.
2. **`gh --attach` rejects alt text on a video** ("cannot set alt text on video"), so every `publish_pr` with a demo failed.
   - **Fix:** videos are attached by bare path.
3. **Agent commits carried AI attribution** (`Co-Authored-By: Claude …`). That's against the user's policy, which is one-line `type: subject` messages with no trailers and no AI mentions.
   - **Fix:** a new `ai-attribution` library skill (the user's template), the preamble rule, and a mechanical message-only sanitizer at stage end and before rebase pushes. Polaris's own commits use `chore: <stage> stage for <order>`, and land squash-merges with a validated one-line subject and an empty body. See [[codebase/commit-attribution-sanitizing]].
   - **Verified live:** after the rework round, every commit on PR #1 is one line with no `Co-Authored-By`.
4. **Agent `gh` calls resolved to the real upstream repo**, because the clone has an `upstream` remote and `gh` prefers it. They 404'd, and nothing was written upstream (checked: no comments, issues, PRs or branches).
   - **Fix in progress:** set `GH_REPO` for agent sessions.
5. **The Linear rate limit locked Polaris out for about an hour** after about 40 minutes with two orders at a 15s poll. Effect retries ignored `RetryAt`, and a stuck tracker effect blocked the order's GitHub `publish_pr`.
   - **Fix in progress:** schedule retries at `RetryAt`, run tracker and GitHub effects in separate lanes, and cut the request volume.

## Notes

- `revise`'s reply cited the pre-rewrite SHA `6a07ab4`. The commit itself was clean; its SHA changed because older commits below it still carried attribution from before fix 3. Clean commits keep their SHA, so this was a one-time effect.
- Commits made before fix 3 keep their scoped or capitalised first lines (for example `feat(settings): …`). The sanitizer strips attribution but never rewords a first line.
