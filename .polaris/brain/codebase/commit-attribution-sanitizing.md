# Commit Attribution Sanitizing

Polaris delivers commits with one-line messages and no AI attribution. The policy is in the `ai-attribution` library skill; the code is `internal/commitmsg` (rules), `worktree/sanitize.go` (rewrite) and `loop/commit_policy.go` (when it runs).

- **Where it runs:** `commitStage` (and a failed land's `landStageHead`) sanitizes the order's commits right after the session ends, before `stage_completed` records the head. `rebase_order` runs it again after its rebase, for branches older than the policy. Not in the `push_branch`/`open_draft_pr` handlers: they run while the next stage's agent works in the same worktree, and rewriting there would race it and leave `Delivery.HeadSHA` stale.
- **Why HeadSHA stays consistent:** the rewrite happens before the head is recorded, so the reducer only ever sees the rewritten SHA. No new event was needed.
- **Plumbing, not filter-branch:** `cat-file commit`, then `hash-object -t commit -w` with the same headers (tree, author, committer) and mapped parents, then `update-ref <branch> new old`. Clean commits keep their SHA, so it's idempotent. Signatures are dropped from rewritten commits. It takes the expected branch and returns `ErrBranchMismatch` when the worktree has another checked out; the loop then logs and skips, so a wrong branch is never rewritten.
- **Proof stays fresh:** proof stamped at a pre-rewrite SHA is compared by `git diff` (phase 43), and message-only rewrites have an empty diff. The old commits stay in the branch reflog, so git can still compare against them.
- **Pushes:** `Push` leases on the remote-tracking ref (the head last pushed from this repo), so the rewritten head replaces the old one; `rebase_order` leases on `HeadSHA`, which is already the rewritten head.
- **First line is never reworded.** An AI mention left in it is logged and emitted once as a `commit.ai_mention` loop event.
- **Land:** `merge.sh "<type>: <subject>"` validates the subject and passes `--subject` with `--body ""`, so the squash commit is one line.
