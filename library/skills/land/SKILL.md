---
name: land
description: >-
  Delivery land stage. Polaris adds it when a reviewer approves an order (tracker state
  Merging). Rebases the order branch onto the PR's base, pushes with a lease, runs the
  project's tests, waits for CI and fixes failures (at most 2 tries), refuses while a
  review thread is unresolved, then squash-merges with gh pr merge --match-head-commit.
  Reports exactly one outcome: merged, conflict, ci_failed or unaddressed_comments. Not
  scheduled directly. Triggers: "land", "land the PR", "merge the approved PR".
stage_kind: land
---

# Land

Merge the order's approved PR safely, or report why it can't be merged yet. You run in the order's worktree, on the order branch, after a reviewer approved the PR.

Work fully autonomously. Never ask the user.

**Your deliverable is one outcome report.** Every path through this skill ends in exactly one `report.sh` call, and nothing runs after it. The report is the stage's result: when your session ends, Polaris reads the outcome from that `stage_message`, and any outcome but `merged` fails the land stage. You don't need to exit with an error:

| Outcome | When | What Polaris does |
|---|---|---|
| `merged` | `merge.sh` succeeded | Waits for GitHub to report the PR merged, then completes the order and deletes the branch |
| `conflict` | the rebase onto the base conflicted | Adds a `resolve` stage, then proves the branch again (the proof stages, or a drive order's re-prove drive stage), returns the PR to review |
| `ci_failed` | checks still fail after 2 fixes, CI timed out, or landing broke some other way | Returns the order to review |
| `unaddressed_comments` | a review thread is unresolved | Returns the order to review |

Polaris confirms a merge only from GitHub's PR state, never from your report, so never report `merged` for a merge that didn't happen (`report.sh` refuses unless `merge.sh` succeeded). Don't emit `stage_yield` or any other stage event: the report is the only one.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below). They keep their files in `<state_dir>/land/$POLARIS_ORDER_ID/`. Each prints its result on the first line of stdout; act on that line. They push to the project's `[github].remote`, which `polaris proof config --json` reports as `remote` (`REMOTE` below). The base is the PR's own base branch.

Every `gh` call, the scripts' and your own (`gh run view`, `gh run rerun`), relies on `GH_REPO`, the delivery repository (`owner/repo`) Polaris sets for the session. Without it gh guesses from the checkout's remotes and can reach another project, such as the upstream one, so the gh scripts refuse to run when it is missing. Don't override it or pass another `--repo`.

```sh
S=$POLARIS_SKILL_DIR/scripts
REMOTE=$(polaris proof config --json | jq -r .remote)
```

## 1. Find the PR and rebase

```sh
"$S/start.sh"
```

It prints `OPEN <number> <base> <branch>`. If it prints `MERGED <number> <sha>`, an earlier attempt already merged the PR: go straight to step 6 and report `merged`. If it fails (no PR, wrong branch, draft PR, closed PR), report `ci_failed` with its error.

```sh
"$S/rebase.sh"
```

- `rebased <sha>`: the branch is on `$REMOTE/<base>` and pushed with `--force-with-lease`.
- `conflict`: the rebase conflicted and was aborted. Don't resolve it here; the `resolve` stage does that:

  ```sh
  "$S/report.sh" conflict "Rebase onto $REMOTE/<base> conflicted in <files from the rebase log>"
  ```

- a refused push means someone else pushed to the branch. Don't overwrite it: report `ci_failed` with the error.

## 2. Run the checks locally

```sh
"$S/checks.sh"
```

It runs the same test runner the `test` skill's scripts pick (`go test`, vitest or jest, `xcodebuild test`, or none) on HEAD, and keeps the result for the coverage baseline. Give it a long timeout. If the project's tests need extra arguments, pass them after `--` (for example `"$S/checks.sh" -- -- -tags integration ./...`). Failures listed as `FAIL …` lines count as a check failure (step 3).

## 3. Wait for CI and fix failures

```sh
"$S/ci.sh"
```

It waits up to 30 seconds for checks to appear on the PR's head, then polls them until they finish or `LAND_CI_TIMEOUT` (30 minutes by default) runs out. Run it in the background and wait for it to exit. The limit is per head, so a second run for the same head doesn't extend it.

- `none`: the PR has no CI. Continue.
- `passed`: continue.
- `failed`: one `FAIL <name> <link>` line per failed check.
- `timeout`: checks were still pending at the limit, listed as `PENDING <name> <link>`. Don't wait longer and don't count it as a fix. Report:

  ```sh
  "$S/report.sh" ci_failed "CI timed out: <pending check names> still pending after 30 minutes"
  ```

**Fixing, at most 2 tries in total** across local and CI failures:

1. Read why it failed: for GitHub Actions, `gh run view <run id> --log-failed` (the run id is in the link). For other CI, open the link with `gh` or report what you can see.
2. Fix the cause in the code. Don't skip, disable or loosen tests or checks, and don't change CI config to get green.
3. Commit with one line and no body or trailers (`git commit -m "fix: <what changed>"`, see the `ai-attribution` skill) and push: `git push --force-with-lease "$REMOTE" <branch>`.
4. Run `checks.sh`, then `ci.sh` again.

A failure that isn't caused by this branch (an outage, a flaky check that passes on retry with `gh run rerun <run id> --failed`) may be retried once without counting as a fix. After 2 fixes that still fail:

```sh
"$S/report.sh" ci_failed "CI still failing after 2 fixes: <check names and the first error>"
```

## 4. Check the review threads

```sh
"$S/threads.sh"
```

- `resolved`: continue.
- `unresolved`: one `<path>:<line> <url>` line per thread. Don't resolve threads or reply to them yourself; the reviewer decides. Report:

  ```sh
  "$S/report.sh" unaddressed_comments "<n> unresolved review threads: <path:line, ...>"
  ```

## 5. Merge

Write the squash commit's subject: the whole change in one line, `<type>: <subject>`, ending in `(closes #N)` when the order's issue is GitHub issue N (the PR body's `Fixes #N` line says so). `type` is one of `feat fix docs style refactor test chore perf ci build`, lowercase, with no scope and no `!`; the subject starts lowercase, has no trailing period, and the line is at most 71 characters with no AI mention (see the `ai-attribution` skill). Describe what the PR does, not the PR title's issue key:

```sh
"$S/merge.sh" "feat: show why sign-in failed (closes #12)"
```

It refuses a subject outside that format, and refuses unless the tree is clean, `checks.sh` ran on this exact HEAD, and the PR's head on GitHub is this HEAD. Then it runs `gh pr merge <number> --squash --match-head-commit <HEAD> --subject "<subject>" --body ""`, so the merge commit is that one line with no body, and GitHub refuses the merge if anything was pushed after the check. It never passes `--delete-branch`: Polaris deletes the branch after GitHub reports the merge, and gh's local branch cleanup misbehaves in a worktree. After the merge it copies the local test result to `<baseline_dir>/<merge sha>.json`.

Never run `gh pr merge` yourself. If `merge.sh` refuses the subject, fix the subject and run it again. If it refuses because HEAD changed, run `checks.sh` again (and `ci.sh` if you pushed), then `merge.sh`. If GitHub refuses the merge (branch protection, a required review, the head moved), report `ci_failed` with its error.

## 6. Report

```sh
"$S/report.sh" merged "Squash-merged PR #<number> as <merge sha>"
```

Then stop. Leave the worktree clean: Polaris commits anything left in it to the order branch.
