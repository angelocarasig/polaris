---
name: quality
description: Post-cook quality gate. Reviews the order branch's diff and its registered proof for correctness, scope discipline, and principle compliance, registers a quality note with polaris proof add --kind quality, and emits a stage_message verdict. Triggers after execute stages, on '/quality', 'review this', 'check the work', 'assess quality'.
schedule: "Follow-up stage after execute."
stage_kind: proof
---

# Quality

Review the order's whole branch and its proof, register a quality note for the reviewer, then emit a `stage_message` event with your verdict. See `references/stage-message-schema.md` for the event schema.

Operate fully autonomously. Never ask the user. You run in the order's worktree, on the order branch. **Don't push**: Polaris pushes the branch and updates the PR.

This is a proof stage, so it runs again after every rework round. Each run reviews the whole branch as it is now, not only the latest commits.

## Step 0 -- Find the change

`gh` relies on `GH_REPO`, which Polaris sets to the delivery repository when GitHub delivery is on, so `gh pr view` reads the order's PR and not one in another remote such as the upstream project. Don't override it.

```sh
BASE=$(gh pr view --json baseRefName --jq .baseRefName 2>/dev/null) ||
  BASE=$(git symbolic-ref --short refs/remotes/origin/HEAD 2>/dev/null | sed 's#^origin/##')
BASE=${BASE:-main}
git fetch --quiet origin "$BASE" 2>/dev/null || true
BASE=$(git rev-parse --verify --quiet "origin/$BASE" || echo "$BASE")
git diff --stat "$BASE"...HEAD
git log --oneline "$BASE"..HEAD
git diff "$BASE"...HEAD
polaris proof list
```

Review both: the diff is what changed, and `polaris proof list` is the evidence the earlier proof stages registered (demo video and screenshots, test results, docs summary). Each item's `sha` is the commit it was registered at; Step 6 decides which items are stale.

## Step 1 -- Load Principles

Read `.polaris/brain/principles.md` and follow every `[[wikilink]]`. These govern the review. Do NOT skip this.

## Assessment Pipeline

Run in order. Stop early and reject on any high-severity finding.

### 1. Scope Check

- Read the plan phase the cook was assigned (from the cook's initial prompt or mise context).
- Use `git diff --stat "$BASE"...HEAD` and `git log --oneline "$BASE"..HEAD` from Step 0.
- Flag files changed outside the plan phase's stated scope as scope violations.

### 2. Code Quality

- `go vet ./...` and `go test ./...` must pass.
- Run `sh scripts/lint-arch.sh` if it exists.
- Check error handling follows project conventions (failure-state messages, not expectation messages).

### 3. Principle Compliance

- For each changed file, check against loaded principles.
- Common violations: bolted-on changes instead of redesign (redesign-from-first-principles), missing verification (prove-it-works), unnecessarily added complexity (subtract-before-you-add).

### 4. Test Evidence

- New behavior must have new tests.
- Tests must assert outcomes, not implementation details.
- Check coverage of edge cases mentioned in the plan phase.

### 5. Runtime Verification

- If the plan phase specifies runtime checks, verify they were performed.
- "It compiles" is not verification.

### 6. Proof Check

- Read every item in `polaris proof list`. Expect a `tests` item, a `docs` item, and `video` and `screenshot` items when the project has `[proof.ios]` (`polaris proof config --json` shows a non-null `ios`).
- When a stage registered the same kind more than once (an earlier run or rework round), judge its newest items.
- **Staleness.** Later stages commit too (`docs` runs after `verify-ios` and `test-proof`, and Polaris commits leftovers after each stage), so a `sha` behind `HEAD` is normal. A `tests`, `video` or `screenshot` item is stale only when code changed since it was stamped. Prose doesn't count: any `*.md` file and anything under `.polaris/brain/` (the same rule Polaris's review page uses):

  ```sh
  git diff --name-only --no-renames <sha> HEAD | grep -v -i -e '\.md$' -e '^\.polaris/brain/'
  ```

  Any output means the item is stale. An item with no `sha`, or one git can't compare, is stale too. Check the `docs` item against `HEAD` the same way, so code committed after the docs stage counts against it.
- Flag missing proof, stale proof, failing tests in the `tests` item, and screenshots or a demo that don't show the change the diff makes.
- A `sha` that is no longer on the branch is normal too: Polaris rewrites commit messages to remove AI attribution, which changes SHAs but not trees, and the diff check above still works on the old commit.

### 7. Commit Messages

- `git log --format=%s <base>..HEAD` must show one-line `<type>: <subject>` messages that follow the `ai-attribution` skill: a listed lowercase type with no scope or `!`, a lowercase subject with no trailing period, at most 71 characters, and no AI mention. Polaris removes trailers and bodies itself but never rewords a first line, so flag each message that breaks the format as a minor finding naming the commit.
- Your quality note is quoted in the PR body, so it mentions no AI tool either.

## Quality Note (always)

Write the note **outside the worktree**, then register it. Every run registers exactly one quality note, accepted or rejected. Never finish without one.

```sh
OUT="${TMPDIR:-/tmp}/polaris-quality-$POLARIS_ORDER_ID"
mkdir -p "$OUT"
```

`$OUT/quality.md` starts with `## Quality: accepted` or `## Quality: rejected`, then one bullet per finding (`path:line`: the issue, its severity, the principle it breaks), then a line naming the proof you checked. If there are no findings, say so in one line.

```sh
polaris proof add "$OUT/quality.md" --kind quality --title "Quality: <accepted | rejected, N issues>"
```

`polaris proof add` stamps the note with the current commit. If it warns that the worktree is dirty, discard the stray change and register again.

## Verdict

Emit a `stage_message` event with your assessment:

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_message --payload '<json>'
```

**Accept**: Emit with `blocking: false`. The pipeline continues to the next stage.

```json
{ "message": "All checks pass. Tests green, scope clean.", "blocking": false }
```

**Reject**: Emit with `blocking: true` (or omit `blocking`). The order doesn't advance: Polaris parks the stage for human review in the Polaris UI, with your message as the reason, and a human decides what happens next.

```json
{ "message": "Rejected: 3 high issues. [1] Missing test for edge case in handleCompletion. [2] Scope violation: modified cook_merge.go outside plan phase scope. [3] Error message uses expectation form.", "blocking": true }
```

Write the message as natural language a human reviewer can act on. Include specific file paths, line context, and principle violations.

## Non-blocking Issues

Issues that don't warrant rejection (style nits, minor improvements, documentation gaps): list them in the quality note as non-blocking, so the reviewer sees them in the PR.

## Principles

- [[prove-it-works]]
- [[outcome-oriented-execution]]
