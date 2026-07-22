---
name: revise
description: >-
  Delivery rework stage. Polaris adds it when a reviewer moves an order to Rework. Reads
  every PR comment, review and unresolved line thread left since the last review
  request, fixes each item or pushes back with reasons, commits on the same branch, and
  replies to every comment with gh. Not scheduled directly. Triggers: "revise", "address
  the review comments", "apply rework feedback".
stage_kind: revise
---

# Revise

Apply the reviewer's rework feedback on the order branch and answer every comment. Polaris re-runs the proof stages after you and puts the PR back in review, so your job ends at committed fixes plus replies.

Work fully autonomously. Never ask the user. You run in the order's worktree, on the order branch. Commit there and **don't push**: Polaris pushes the branch.

## 1. Read the scheduling context

Your prompt has a `Scheduling context:` line in this form:

```
round N · PR #<number> · feedback since <RFC3339 time> · <summary>
```

Set the variables from it:

```sh
PR=<number>
SINCE=<RFC3339 time>   # normalise to UTC, e.g. 2026-11-28T03:04:05Z
```

The summary is trimmed and incomplete. **Treat GitHub as the source of truth** and read the feedback in full. `SINCE` is when Polaris last asked for review; only feedback newer than that belongs to this round. GitHub timestamps are UTC with a `Z`, so convert `SINCE` to the same form (drop fractional seconds and any offset) and the string comparisons below are correct. If the time is missing or zero, use `SINCE=1970-01-01T00:00:00Z`.

## 2. Collect the feedback

The PR author and Polaris share one GitHub account, so the author's login can't tell you who wrote a comment. Polaris's own comments carry a `<!-- polaris:… -->` marker, such as the `<!-- polaris:reply -->` you add below. **Skip every comment whose body contains `<!-- polaris:`**. Everything else is reviewer feedback, even when it comes from the same login.

Every `gh` call below relies on `GH_REPO`, which Polaris sets to the delivery repository (`owner/repo`, where the PR lives). `gh pr` reads it, and the `gh api` calls name it as `$GH_REPO`. Never drop it or pass another `--repo`: the checkout can have other remotes, such as the upstream project, and without `GH_REPO` gh may pick one and comment there. If `GH_REPO` is empty, stop and say so in your final message.

**Conversation comments and review bodies:**

```sh
gh pr view "$PR" --json comments,reviews --jq "
  [(.comments[] | select(.createdAt > \"$SINCE\") | {kind: \"comment\", id, at: .createdAt, body}),
   (.reviews[] | select(.submittedAt > \"$SINCE\" and .body != \"\") | {kind: \"review\", id, state, at: .submittedAt, body})]
  | map(select(.body | contains(\"<!-- polaris:\") | not))"
```

**Line comments** come only from the REST endpoint:

```sh
gh api "repos/$GH_REPO/pulls/$PR/comments" --paginate --jq "
  .[] | select(.created_at > \"$SINCE\")
      | select(.body | contains(\"<!-- polaris:\") | not)
      | {id, thread: (.in_reply_to_id // .id), path, line: (.line // .original_line), at: .created_at, body}"
```

`thread` is the id of the thread's first comment. Replies always go to that id, because GitHub rejects replies to a reply.

**Resolved threads**, to drop from the line comments:

```sh
gh api graphql --paginate -F owner="${GH_REPO%/*}" -F repo="${GH_REPO#*/}" -F number="$PR" -f query='
  query($owner: String!, $repo: String!, $number: Int!, $endCursor: String) {
    repository(owner: $owner, name: $repo) {
      pullRequest(number: $number) {
        reviewThreads(first: 100, after: $endCursor) {
          pageInfo { hasNextPage endCursor }
          nodes {
            isResolved
            isOutdated
            path
            comments(first: 100) { nodes { databaseId createdAt body } }
          }
        }
      }
    }
  }' --jq '.data.repository.pullRequest.reviewThreads.nodes[]
  | select(.isResolved) | .comments.nodes[0].databaseId'
```

Drop every line comment whose `thread` is in that list: the reviewer has already resolved it. Keep comments on outdated but unresolved threads, and check whether the code they point at still exists.

Number what's left as a work list: one item per conversation comment, per review body, and per line thread (several new comments in one thread are one item). If the list is empty, the reviewer left feedback only in the tracker: work from the summary in the scheduling context and say so in your final message.

## 3. Address each item

For each item, choose one:

- **Fix:** make the change the reviewer asked for. Read the surrounding code first, and fix the same problem anywhere else it occurs on the branch.
- **Push back:** when the request is wrong, out of the order's scope, or conflicts with the plan or the project's principles. Keep the code as it is and write down the concrete reason: what breaks, what it conflicts with, or where it belongs instead. Pushing back is a valid outcome. Silently skipping an item isn't.

Ambiguous requests: pick the reading that best matches the order's goal, make the change, and state the reading in your reply.

Then run the project's checks (build, tests, linters) and fix what you broke. Commit one logical change per commit. Each message is exactly one line, `<type>: <subject>`, with no body and no trailers (see the `ai-attribution` skill); the review is cited in your replies, not in the commit:

```sh
git commit -m "fix: <what changed, lowercase, no period>"
```

## 4. Reply to every item

Reply after committing, so you can cite the short commit SHA. Every reply body starts with `<!-- polaris:reply -->` on its own line, so later rounds and other Polaris stages skip it.

**Line threads:** one reply per thread, to the thread's first comment id:

```sh
gh api -X POST "repos/$GH_REPO/pulls/$PR/comments/<thread>/replies" \
  -f body="<!-- polaris:reply -->
Fixed in <sha>: <what changed>."
```

For pushback: `Not changed: <reason>.`

**Conversation comments and review bodies** have no reply thread. Post one PR comment that answers each of them in order, quoting the first line of each:

```sh
gh pr comment "$PR" --body-file <file>
```

The file starts with `<!-- polaris:reply -->`, then one `> <quoted line>` block per item, each followed by `Fixed in <sha>: …` or `Not changed: …`.

Don't resolve threads, edit or delete the reviewer's comments, change the PR's draft state, or move the tracker issue. The reviewer and Polaris handle those.

## 5. Finish

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Round N: fixed <F>, pushed back on <P> of <T> items on PR #<number>"}'
```

If a fix proves impossible (for example it needs access you don't have), still reply to that item explaining why, commit what you could, and report it in the message with `polaris event emit --session $POLARIS_SESSION_ID stage_message --payload '{"message": "...", "blocking": true}'` before exiting.
