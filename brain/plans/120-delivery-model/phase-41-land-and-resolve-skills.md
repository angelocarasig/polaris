Back to [[plans/120-delivery-model/overview]]

# Phase 41 — `land` and `resolve` Skills

**Depends on:** 24, 32, 33, 35, 37, 39. **Lane:** F.

## Goal
- `land` merges an approved PR safely and reports a structured outcome.
- `resolve` fixes rebase conflicts.

Use the `skill-creator` skill. Evaluate `openai/skills@gh-fix-ci` as reference only.

## Changes
- **New `library/skills/land/SKILL.md`** (`stage_kind: land`, no `schedule`):
  1. `git fetch` and `git rebase origin/<base>`. On conflict, run `git rebase --abort` and report the outcome `conflict`.
  2. `git push --force-with-lease`.
  3. Run the project's checks locally: the same runner `test-proof` picks.
  4. **CI:** if `gh pr view --json statusCheckRollup` has any checks, run `gh pr checks <n> --watch` and fix any failures (at most 2 tries, otherwise outcome `ci_failed`). If there are no checks after a 30-second grace period, skip CI. `gh pr checks --watch` exits 1 straight away with "no checks reported" when there are none.
  5. If any review thread is unresolved (`reviewThreads { isResolved }`), report the outcome `unaddressed_comments`.
  6. `gh pr merge <n> --squash --match-head-commit <sha>`. **No `--delete-branch`:** Go deletes the branch after `pr_merged`, and `-d` misbehaves inside a worktree.
  7. After a successful merge, copy step 3's tests JSON to `<baseline_dir>/<merge_sha>.json` (from `polaris proof config --json`), so later orders can show a coverage change.

  **Reporting:** `polaris event emit --session $POLARIS_SESSION_ID stage_message --payload '{"message":…,"blocking":false,"outcome":"merged|conflict|ci_failed|unaddressed_comments"}'`. Exit 0 only when the outcome is `merged`. Go confirms the merge from GitHub's state (phase 33), never from this report.
- **New `library/skills/resolve/SKILL.md`** (`stage_kind: resolve`):
  1. rebase onto `origin/<base>`
  2. resolve the conflicts keeping both sides' intent
  3. run the tests
  4. `git push --force-with-lease`
  5. register a short `quality`-kind note describing the conflict and how it was resolved

  The proof stages run again afterwards.

## Data structures
None.

## Routing
Skill creation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** both skills are registered but not schedulable. A reviewer reads them to confirm `land` never merges without the `--match-head-commit` guard, and that it reports exactly one outcome.
- **Runtime:** needs P2. In the sandbox:
  - approve a PR, which then squash-merges and the order completes
  - force a conflict: `resolve` runs and the PR returns to review
  - leave an unresolved thread: `land` refuses and the order is back `in_review` with `LastLandError`
