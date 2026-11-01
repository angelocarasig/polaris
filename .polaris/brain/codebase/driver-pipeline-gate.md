Back to [[archive/plans/121-driver-pipeline/phase-16-gate]]

# Driver Pipeline Gate (Plan 121 Phase 16)

**Status: GATE PASSED** on 2026-12-01: steps 1–3 met. An independent review checked every claim against GitHub, Linear, the ledgers and the logs. The user then chose to start fresh instead of reviewing aletheia #2: it was closed unreviewed, `aletheia-ios/aletheia` was deleted and recreated from its full git history (main and tags), the test issues were deleted, and the ALE team is being rebuilt so numbering restarts at ALE-1. The PR links below no longer resolve.

## Step 1: end-to-end loop test

`loop/e2e_test.go` (the harness is in `loop/e2e_harness_test.go` and `loop/e2e_world_test.go`) runs three tickets through the real loop, the CLI binary, git, the library skills, the local tracker, config and effects. Only the model, GitHub and simctl are faked. It covers:
- gather and review-design
- two teacher ⇄ student pairs: a real merge conflict resolved by reopening the student, and fix rounds both by reopening a pair and by discarding a failed student for a fresh pair
- audit and code review
- pilot, tester and profiler under the 2-lease simulator queue across tickets
- scribe, and chronicle filing a `## Parked` cleanup issue
- `order ready` refusing stale test results, then the re-test, then a PR with all proof fresh
- a user steer that rewrites `plan.md`, a stall caught by `watch`, the 6-agent cap, and 3 concurrent tickets

It found two drive-skill bugs: pilot and tester sharing the order branch, and stale proof on every PR. Both were fixed.

## Step 2: live run on polaris-sandbox (Go and web, local tracker)

**Ticket 7,** "Show the word and line count under the textutil preview's result". It ran on a web preview page added to the sandbox for the gate.
- **Run:** one drive stage, then 12 agents: gatherer, reviewer, 2 teacher ⇄ Haiku student pairs, auditor, code reviewer, pilot (Playwright), tester, scribe, chronicler.
- **Result:** in review after 54 minutes, at a cost of $6.15 for the ticket ($6.59 including the scheduler session). The Haiku students cost about $0.01 each.
- **PR:** [polaris-sandbox#7](https://github.com/angelocarasig/polaris-sandbox/pull/7). Ready, with a demo video, 8 screenshots and 38 passing tests, every item stamped with the head `d896ee6` (none stale). Six one-line commits.
- **Issue page:** live diff, gallery and steer box visible; the roster is evidenced by the API roster log. The sandbox screenshots predate the `cloneLoopState` and cost fixes, and show "0 agents" and $0.44. The fixed page is shown on ALE-10 below.

**Bugs found and fixed:**
- **The loop woke itself every ~15 ms forever.** Each cycle rewrote `orders.json` and truncated `control.ndjson`, and fsnotify started the next cycle. The two live processes sat at 100% and 49% CPU. Fixed by writing only changed bytes; the test goes from 559 cycles in 3 s to about 4.
- **`cloneLoopState` dropped each order's driver, its agents and the simulator pool,** so the issue page showed "0 agents" for an order in review.
- **Costs counted only live sessions:** $0.44 shown against $6.59 spent.
- **A student could report done with uncommitted work.** That is now refused.

## Step 3: live run on Aletheia (Linear and iOS)

**Ticket [ALE-10](https://linear.app/aletheia-reader/issue/ALE-10),** "Codify the house style: swift-format config and a no-comments check in pre-push", filed with `polaris issue create`.
- **Run:**
  - one drive stage, then 13 agents including a fix round
  - the pilot and profiler were skipped by the driver's plan, since nothing is user-visible
  - the tester timed a 100-file push
- **Cleanup issue:** a third teacher, spawned by the driver as plan unit U3, filed [ALE-11](https://linear.app/aletheia-reader/issue/ALE-11) in Backlog with the `polaris` label. It lists 2,093 format and 272 `MARK` violations across 316 files. The chronicler's own path to a tracker issue is proven only by the fake-runtime e2e.
- **No-comments rule:** a Python script, `scripts/hooks/no-comments.py`, rather than SwiftLint. The ticket ruled SwiftLint out because it isn't installed and would be a new dependency for every contributor.
- **Issue page on the fixed build:** 13 agents with the driver Done, the Linear and GitHub quick links, and a total cost of $16.10 across both runs.
- **PR:** [aletheia-ios/aletheia#2](https://github.com/aletheia-ios/aletheia/pull/2), ready.
  - It adds `.swift-format`, `scripts/hooks/no-comments.py` (the Swift file header is excepted), the `pre-push` and `merge-local` gates, tests and README docs.
  - 21 commits with no bodies or attribution. One subject is 74 characters, over the 71-character policy; a student wrote it in a fix round after the audit had run.

**Bugs found and fixed:**
- **The order audit dropped an in-review order (ALE-9) and its delivery tracking** when the library's old stage skills were deleted. ALE-9's PR #1 is still open but untracked. Now:
  - orders in review or landing, or with nothing left to run, are never dropped;
  - a delivered order fails with its branch and PR kept;
  - a re-proposed failed order is requeued on its branch and PR (merged refuses, closed starts fresh from its scheduled stages, judged by stage provenance).
- **A promoted order whose skill wasn't installed was silently normalized away.** It now raises `promotion.failed`, a warning, and a note in the next schedule prompt. `skills install` prunes dead links.
- **GitHub refused a 116 KB PR body** (the limit is 65,536). The renderer now fits the body under 60,000 bytes, cutting each note fairly with its own truncation line, closing open fences and re-fitting after the upload links are written.

**Operational findings:**
- **The ALE team's Linear–GitHub automation is still on.** It moved ALE-10 from In Review back to In Progress 2 seconds after Polaris moved it. Polaris ignored the flip, and the state was restored by hand. **Turn the automation off** for Polaris teams (Linear: Team settings → Workflow → Pull request automations).
- **`~/.polaris/skills` must be re-linked after a library change** (`polaris skills install --from <library>`). The startup warning now names missing skills.

## Not covered

- Landing both PRs: the user reviews them first.
- **ALE-9's PR #1** on aletheia-ios/aletheia is open and untracked, left by the old order-drop bug. The user decides whether to close or merge it.
- **Small follow-ups seen on the fixed build:**
  - after a restart, the issue page's driver feed says "Session not found";
  - the cancelled `track .polaris/ in git` order still shows in the sidebar;
  - the sandbox scheduler's session meta still says running after its process ended.
- **A baseline build for the pilot.** It currently judges new findings against pre-existing ones by judgment.
- **Enforcing the 71-character subject limit per commit.** The sanitizer strips attribution but never rewords a subject, and the audit runs before fix rounds.
