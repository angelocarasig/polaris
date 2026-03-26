Back to [[plans/120-delivery-model/overview]]

# Phase 32 — GitHub Client (`gh` and `git` Wrapper)

**Depends on:** 15. **Lane:** E2, independent of E1.

## Goal
A thin, typed boundary for pushing, PR create/edit/ready/close/comment, and reading PR state, comments and files. Go never merges; the `land` agent does.

These facts were checked against the local gh 2.104.0 `--help` and GitHub's docs.

## Changes
- **New `github/client.go`** (`Client{Bin, Dir, Env, Remote, Base}`):
  - **Startup checks** (each failure is a fatal start error with a fix):
    - `gh --version` must be 2.99 or newer, because of `--attach`
    - `gh auth status --hostname github.com`, otherwise "run gh auth login"
    - `gh repo view --json viewerPermission` must be ADMIN, MAINTAIN or WRITE
  - **`Push(branch)`:** `git push --force-with-lease <remote> <branch>`.
  - **`CreatePR(branch, title, bodyFile, attachments, draft)`:** `gh pr create --head … --base … --title … --body-file … [--draft] [--attach f#alt]…`. Paths referenced inside the body file resolve relative to that file.
  - **`EditPR(n, bodyFile, attachments)`:** `gh pr edit n --body-file … --attach …`. There is **no** `--draft` on edit.
  - **`MarkReady(n)` / `MarkDraft(n)`:** `gh pr ready n` / `gh pr ready n --undo`.
  - **`ClosePR(n)`**, **`CommentPR(n, body)`.**
  - **`ViewPR(n)`:** `gh pr view n --json number,url,state,isDraft,headRefName,headRefOid,baseRefName,mergeCommit,mergedAt,closedAt,reviews,comments,files`. `state` is OPEN, CLOSED or MERGED; `MergeSHA` is `mergeCommit.oid`.
  - **`LineComments(n)`:** `gh api repos/{owner}/{repo}/pulls/n/comments --paginate` (id, body, path, line, created_at, user.login). These aren't available from `pr view`.
  - **`PRForBranch(branch)`:** `gh pr list --head <branch> --state all --json number,url,state,headRefOid,isDraft --limit 1`.
  - **`DeleteRemoteBranch(branch)`:** `gh api -X DELETE repos/{o}/{r}/git/refs/heads/<branch>`. A 422 for an already-deleted branch counts as success.
  - **`RemoteHead(base)`:** `git ls-remote <remote> refs/heads/<base>`.
- **`config`:** add `[github]` with `draft_pr_on_start` (default true), `remote` (default `origin`) and `base` (default `main`).
- **`loop/types.go`:** a `GitHub` interface on `Deps`, with an in-memory fake for loop tests.
- **Test convention:**
  - tests write a `#!/bin/sh` fake `gh` into `t.TempDir()` that switches on `$*`, prints `testdata/*.json` and appends its arguments to a log
  - follow `e2e/helpers_test.go:161-187` (writeFile and chmodExec) and the PATH-in-`cmd.Env` pattern from `startup/integration_test.go:61`

## Data structures
- `PRState{Number, URL, State, Draft, HeadSHA, MergeSHA, Files []string, Reviews[], Comments[]}`
- `LineComment{ID, Body, Path, Line, CreatedAt, Author}`

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:** fake-`gh` tests for every method, checking the logged arguments; the version and auth error mapping; a 422 on delete counts as success.
- **Runtime:** needs P2 (a sandbox GitHub repo). Against it:
  - push a branch
  - create a draft PR with a PNG and an MP4 attached
  - edit the body and mark it ready
  - view it and list line comments

  Check that the MP4 shows as a player when it's alone in its paragraph.
