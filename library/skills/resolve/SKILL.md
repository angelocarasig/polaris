---
name: resolve
description: >-
  Delivery conflict stage. Polaris adds it when the order branch no longer rebases
  cleanly onto its base (main moved, or land hit a conflict). Rebases the branch onto
  <remote>/<base> from [github], resolves each conflict keeping both sides' intent, runs the tests,
  pushes with --force-with-lease and registers a quality note describing the conflict
  and its resolution. Not scheduled directly. Triggers: "resolve", "resolve the rebase
  conflicts", "rebase the order branch onto main".
stage_kind: resolve
---

# Resolve

Rebase the order branch onto its base and resolve the conflicts, so the PR applies cleanly to the current base again. After you, Polaris proves the branch again (the proof stages, or a drive order's "re-prove after rebase" drive stage) and puts the PR back in review, so the reviewer sees fresh proof on the rebased branch.

Work fully autonomously. Never ask the user. You run in the order's worktree, on the order branch. Polaris already aborted the rebase that conflicted, so the branch is as it was before.

## 1. Find the base

`polaris proof config --json` reports the project's `[github]` settings: `remote` is where order branches are pushed, `base` the branch PRs target. The PR's own base wins when there is a PR; `gh pr view` finds it in `GH_REPO`, the delivery repository Polaris sets, not in another remote such as the upstream project. If the remote check below fails, don't fetch or push anything: report it as blocking (step 6).

```sh
BRANCH=$(git rev-parse --abbrev-ref HEAD)
CONFIG=$(polaris proof config --json)
REMOTE=$(printf '%s' "$CONFIG" | jq -r '.remote // ""')
case "$REMOTE" in
'' | *[!A-Za-z0-9._/-]* | -*) echo "resolve: \"$REMOTE\" is not a safe remote name" >&2; exit 1 ;;
esac
BASE=$(gh pr view --json baseRefName --jq .baseRefName 2>/dev/null) ||
  BASE=$(printf '%s' "$CONFIG" | jq -r .base)
git status --short   # must be empty; commit stray work first
git fetch --no-tags "$REMOTE" "$BASE"
OLD=$(git merge-base HEAD "$REMOTE/$BASE")
git log --oneline "$OLD..$REMOTE/$BASE"   # what landed on the base since the branch forked
git log --oneline "$REMOTE/$BASE..HEAD"   # this order's commits
```

## 2. Rebase and resolve

```sh
git rebase "$REMOTE/$BASE"
```

If it finishes without a conflict, the base moved again since the conflict was seen: skip to step 3.

For each commit that stops with conflicts:

1. Understand both sides before editing. `git show REBASE_HEAD` is this order's commit being replayed. `git log -p "$OLD..$REMOTE/$BASE" -- <file>` shows what the base changed in the same file, and the commit messages say why.
2. Resolve each conflict so **both intents survive**: the base's change and the order's change. When the base renamed, moved or reworked code that the order changed, apply the order's change to the new code; don't restore the old shape. Take one side wholesale (`git checkout --ours/--theirs`) only when you've confirmed the other side's change is already contained in it.
3. Remove every conflict marker, `git add` the files, and continue with `GIT_EDITOR=true git rebase --continue`.

Use `git rebase --skip` only for a commit whose whole change is already on the base, and say so in the note. If a conflict can't be resolved without a decision only the reviewer can make (the base removed the feature the order extends), resolve it the way that best fits the order's goal and explain the choice in the note.

Write down each conflict as you go (file, what each side did, how you combined them): it goes in the note in step 5.

Finish the rebase completely. Never leave a rebase in progress: Polaris commits whatever is in the worktree when you stop.

## 3. Run the tests

Run the project's build and tests (`go build ./... && go test ./...` for Go modules, the package manager's test script for JS projects, `xcodebuild test` for Xcode projects), plus its linters if it has them. A rebase that applied cleanly can still break: the base may have changed a function the order calls.

Fix what the combination broke, in its own commit. The message is exactly one line, `<type>: <subject>`, with no body and no trailers (see the `ai-attribution` skill); the note in step 5 explains the rebase:

```sh
git commit -m "fix: adapt <x> to the base's change"
```

Resolving a conflict keeps each replayed commit's message as it is. Don't add attribution to it.

Don't change behaviour beyond what's needed to combine the two sides. Failing tests that also fail on `$REMOTE/$BASE` aren't yours to fix: mention them in the note.

## 4. Push

```sh
git push --force-with-lease "$REMOTE" "$BRANCH"
```

The lease refuses the push if someone else pushed to the branch since Polaris last did. Don't overwrite their work: stop and report it (step 6, blocking).

Skip the push when the branch isn't on the remote (`git ls-remote --exit-code --heads "$REMOTE" "$BRANCH"` fails): the order's PR is held, so its work stays local until the user raises it.

## 5. Register the note

Write the note **outside the worktree**:

```sh
OUT="${TMPDIR:-/tmp}/polaris-resolve-$POLARIS_ORDER_ID"
mkdir -p "$OUT"
```

`$OUT/resolve.md` starts with `## Rebase onto <base>`, then:

- one line: the base commit (`git rev-parse --short "$REMOTE/$BASE"`) and how many commits were replayed
- one bullet per conflict: `path`: what the base changed, what the order changed, how they were combined
- any commit skipped, any follow-up fix commit, and any pre-existing test failure

If the rebase applied cleanly, say so in one line instead of the bullets.

**The PR is not told how the branch was rebased.** Replayed commits, merge commits gone, a commit dropped because the base already had it: that is history of the work, not something a reviewer checks, and your `stage_yield` message records it. Register a note only when a conflict changed how the code behaves, where both sides' logic had to be combined: then the note is that one point, for a reader of the repository, as a `# ` title and simple dot points saying what each side did and how they now work together, with no rebase mechanics, Polaris names or jargon.

```sh
polaris proof add "$OUT/resolve.md" --kind quality --title "<what now works together, in plain words>"
```

## 6. Finish

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Rebased onto <remote>/<base> (<short sha>): <N> conflicts resolved in <files>; tests <passed|failing: names>"}'
```

If you couldn't finish (the push was refused, or the tests fail because of the combination and you couldn't fix it), don't emit `stage_yield`. Abort any rebase still in progress (`git rebase --abort`), then report it before exiting:

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_message --payload '{"message": "...", "blocking": true}'
```
