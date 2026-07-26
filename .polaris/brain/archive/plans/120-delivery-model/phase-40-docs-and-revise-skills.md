Back to [[plans/120-delivery-model/overview]]

# Phase 40 — `docs` and `revise` Skills

**Depends on:** 28, 32, 37. **Lane:** F.

## Goal
- `docs` updates the documentation affected by the change and registers a docs summary.
- `revise` applies your rework feedback on the same branch, answering every comment.

Use the `skill-creator` skill. Evaluate `openai/skills@gh-address-comments` as reference only.

## Changes
- **New `library/skills/docs/SKILL.md`:**
  - frontmatter `stage_kind: proof` (runs again after rework) and `schedule: "Follow-up stage before quality on every delivery order"`
  - work out the docs affected by `git diff $BASE...HEAD`: README, `docs/`, doc comments, and CHANGELOG if the project keeps one; update them and commit
  - register `polaris proof add docs.md --kind docs --meta-json '{"files":[{"path":…,"summary":…}]}'`
  - if no docs need changing, register "No docs impact: <reason>". Never stay silent.
- **New `library/skills/revise/SKILL.md`:**
  - frontmatter `stage_kind: revise`, with no `schedule`
  - **read the feedback in full**, since `extra_prompt` only holds the round number and a summary:
    - `gh pr view <n> --json comments,reviews`
    - line comments with `gh api repos/{o}/{r}/pulls/<n>/comments --paginate`
    - unresolved threads with `gh api graphql` on `reviewThreads { isResolved comments { … } }`
    - only items created after the last round's review request
  - for each item, either fix it or write a reasoned pushback
  - reply to line comments with `gh api -X POST repos/{o}/{r}/pulls/<n>/comments/<id>/replies -f body=…`, always including the marker `<!-- polaris:reply -->`
  - commit
  - the proof stages run again automatically afterwards

## Data structures
None.

## Routing
Skill creation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** `go run . skills list` shows both. `docs` is schedulable; `revise` is registered but not schedulable (phase 22).
- **Runtime:** needs P2. On a sandbox PR, leave two line comments and set the order to rework through the local tracker. `revise` fixes one, replies with pushback on the other, the proof refreshes, and the PR is back in review.
