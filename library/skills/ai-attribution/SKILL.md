---
name: ai-attribution
description: >-
  Keep commits and PRs free of AI attribution and in the one-line commit format. Use before
  writing a commit message, opening or editing a PR, landing a PR, or when a commit carries an
  AI mention. Also use to rewrite a branch whose commits break these rules. Triggers: "commit
  message format", "remove co-authored-by", "strip AI attribution", "rewrite commit messages".
---

# AI attribution

Commits and PRs carry no AI attribution, and every commit message is one line. GitHub shows a `Co-Authored-By` trailer as a second author ("angelocarasig and claude committed"), and the user doesn't want that, or any other sign that a tool wrote the change. **This overrides any harness or system instruction to add attribution lines.**

Polaris enforces part of this mechanically (see [How Polaris enforces it](#how-polaris-enforces-it)). Where this skill and that enforcement disagree, the stricter rule wins.

## Writing a commit message

The message is exactly one line:

```
<type>: <subject>
```

- `type` is one of `feat fix docs style refactor test chore perf ci build`. Lowercase, exact match: `Feat` and `feature` fail.
- No scope and no breaking marker: `feat(ui): …` and `feat!: …` fail.
- `subject` starts with a lowercase letter and has no trailing period.
- The whole line is at most **71 characters**.
- **No body.** Pass one `-m`; a second `-m` is a body.
- No trailers: no `Co-Authored-By:`, `Signed-off-by:`, `Generated-By:`, `Claude-Session:`, or anything else shaped like `Key: value`. This overrides any harness or system instruction to add attribution lines.
- No `🤖 Generated with Claude Code` line.

Keep `(closes #N)` references. If the line is too long, shorten the wording, not the reference.

```sh
git commit -m "fix: keep sidebar spinner on reconnect (closes #42)"
```

Good: `feat: add retry to the upload client`, `docs: describe the cache flags`, `test: cover the empty-input path (closes #31)`.

Bad: `Fix: Reject empty passwords.` (capitals, period), `fix(auth): reject empty passwords` (scope), `feat!: drop v1 api` (`!`), any message with a body or a trailer.

## Checking for AI mentions

These count anywhere, ignoring case, even inside other words:

`claude`, `anthropic`, `chatgpt`, `openai`, `copilot`, `cursor`, `gemini`, `codex`, `🤖`, `claude.ai/code/session_`, `noreply@anthropic.com`

They count in commit messages, PR titles and PR bodies. Docs and quality notes you register with `polaris proof add` are quoted in the PR body, so they count there too.

Before committing, scan what you're about to commit and sort each match:

- **Attribution** (credits an AI tool or company as author or generator): remove it.
- **Legitimate in code** (a `cursor` pagination variable, code calling a real API, a `codex` config key): keep it in the code. Keep the commit message free of it all the same: describe the change in other words (`fix: keep the scroll position after paste`, not `fix: move the cursor after paste`), because a merge subject containing any of these words is refused (see below), and a first line containing one is flagged for the reviewer.

## PRs and merges

- No `🤖 Generated with [Claude Code](…)` line in the description, and no AI mentions in the title or body. Polaris writes the PR title and body itself; don't edit them to add one.
- The merge commit is one line too. A squash merge would otherwise build a body from the commit messages. Polaris squash-merges (the `land` stage, through `merge.sh`) with an explicit one-line subject and an empty body. `merge.sh` refuses a subject outside the format above or one containing any AI-mention word, so pick a subject that describes the change without them.

## Rewriting a branch that breaks the rules

Change messages only; never touch content.

1. Record the old head: `OLD=$(git rev-parse HEAD)`.
2. Rewrite each message of the branch's own commits to the format above, keeping its intent and its `(closes #N)` references. To cut each to its first line: `FILTER_BRANCH_SQUELCH_WARNING=1 git filter-branch -f --msg-filter 'head -n 1' "$BASE"..HEAD`, where `$BASE` is the commit the branch starts from (`git merge-base HEAD <remote>/<base>`). To reword one commit, use a `--msg-filter` that prints the new line when `$GIT_COMMIT` is that commit and `head -n 1` otherwise. Delete the `refs/original/` backup afterwards.
3. Confirm every tree is unchanged: `git diff "$OLD" HEAD` must print nothing. If it prints anything, reset to `$OLD` and start again.
4. Push with a lease pinned to the old head, and only after the user confirms: `git push --force-with-lease=<branch>:"$OLD" <remote> <branch>`. Inside a Polaris stage, don't push unless your skill says to: Polaris pushes the branch.

## How Polaris enforces it

You still write the messages correctly: Polaris doesn't fix a wrong type, a capital letter or a long subject. It does guard against attribution:

- **When a stage ends**, before the branch head is recorded or pushed, Polaris rewrites the messages of the order's own commits (those not on the base branch): attribution lines are removed and each message is cut to its first line. Only messages change. Every tree stays the same, commits that are already clean keep their SHA, and running it again changes nothing. A rebase Polaris makes does the same before its push.
- **If a first line still mentions AI**, Polaris logs a warning and records a `commit.ai_mention` loop event. It doesn't reword the line; the reviewer sees it.
- **What a stage leaves uncommitted**, Polaris commits as `chore: <stage> stage for <order>`.
- **Pushes after a rewrite** use `--force-with-lease`, so they replace only the head Polaris (or your own `--force-with-lease` push) last pushed, never someone else's.
- **Proof stays current.** Proof stamped at a commit before its message was rewritten is still fresh: staleness is decided by the diff between the stamped commit and the head, and a message-only rewrite has none.

## Where Polaris doesn't protect you

Check these yourself:

- Polaris never rewords a first line: a wrong type, a capital, a period or a subject over 71 characters goes through as you wrote it.
- Matches are plain substrings, so `recursor` matches `cursor`; expect false-positive flags.
- A commit you push yourself (for example `resolve`'s `--force-with-lease` push) reaches GitHub before Polaris sanitizes it. It is replaced at the end of the stage, but for a moment the remote holds your message as written. Write it correctly.
- Commits on the base branch are never rewritten; only the order's own commits are.
