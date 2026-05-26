Back to [[plans/120-delivery-model/overview]]

# Phase 34 — Delivery Publish and GitHub Effect Handlers

**Depends on:** 25, 28, 31, 32, 33. **Lane:** E3.

## Goal
- Open a draft PR after the first commit, and keep pushing commits to it.
- When an order reaches `in_review`, publish the PR body built from the proof manifest, attach the media and mark the PR ready.
- Handle every GitHub-side effect the reducer emits.

## Changes
- **HTTP timeouts (from the phase 33 review):** the Linear client uses `http.DefaultClient`, which has no timeout. The poller's 1-minute context bounds polls, but effect handlers and `StartTracker` are unbounded. When you wire the clients in `polaris start`, give the Linear client an `http.Client{Timeout: 30 * time.Second}`. Check that the `gh` runner's commands have a context deadline too.
- **Tracker order (from the phase 31 review):** phase 31 puts tracker effects *before* `publish_pr` in the same event, because effects without a handler blocked the effects after them. Once `publish_pr` has a handler here, move `tracker_transition{in_review}` after it, or emit it from the `pr_updated{draft:false}` follow-up. Otherwise a human could move the issue to Merging while the PR is still a draft or missing. Keep the workpad update first. Update phase 31's effect-order test.
- **Proof links in the workpad:** fill `Workpad.ProofLinks` from the uploaded proof URLs. Phase 31 left it empty.
- **Wire the GitHub client** (added from the phase 32 review). In `polaris start`:
  - build a `github.Client` from `config.GitHub` and set `Dependencies.GitHub`
  - call `github.CheckStartup` **only when delivery is in use**, meaning the project has a git remote matching `[github].remote`. Projects without delivery skip the checks.
  - a failure is a fatal start error that carries the client's fix hint
  - derive `owner/repo` from the `[github].remote` URL and pass `--repo` to `gh repo view` and to the `{owner}/{repo}` API calls. With several remotes and prompts disabled, gh's default-repo resolution can fail or pick the wrong repo (from the phase 32 review).
- **Reducer** (`stage_completed`), emitting only when `Delivery.HeadSHA` changed:
  - `open_draft_pr` when `Delivery.PRNumber == 0`
  - `push_branch` when `Delivery.PRNumber > 0`, so the draft PR shows progress
- **New `loop/delivery.go`**, effect handlers registered in `loop/effects.go`:

  | Effect | What the handler does |
  |---|---|
  | `open_draft_pr` | Does nothing if `[github].draft_pr_on_start = false`. Calls `PRForBranch` first (idempotent). Otherwise `Push`, then `CreatePR(draft = true)` with the title "<KEY>: <issue title>" and a body of "Fixes <KEY>" plus the workpad. Follow-up event: `pr_opened`. |
  | `push_branch` | `Push`. |
  | `publish_pr` (from phases 23 and 24) | `Push`, render the body, `EditPR` with the body and attachments (creating the PR if none exists, with `pr_opened` as the follow-up), `MarkReady`. Follow-up event: `pr_updated{draft: false}`. |
  | `github_pr_comment` (from phase 45) | `CommentPR`, with the body tagged `<!-- polaris:review -->` so the poller doesn't count it as feedback. |
  | `github_close_pr` | `ClosePR`. |
  | `delete_branch` | Remove the order worktree (`worktree.Cleanup` with the branch), delete the local branch, `DeleteRemoteBranch` (a 422 for an already-deleted branch counts as success), and clear `state/proof/<order>/derived` caches. |
- **New `delivery/body.go`:**
  - a pure renderer from (order, issue, manifest, round) to `PRBody{Markdown, Attachments[]}`
  - sections in order:
    1. Summary, from `order.rationale`, falling back to the order's plan as a bullet list. This is the same source phase 46's UI uses, so the PR and the UI match.
    2. Demo, with the newest video **alone in its own paragraph** as `![demo](demo.mp4)` so it plays inline
    3. Screenshots
    4. Tests (a table from tests `Meta`, failures first; `coverage_pct` may be `null` when unmeasured, so render "—", per phase 39)
    5. Docs (from docs `Meta`)
    6. Quality review
    7. A footer with "Fixes <KEY>", the round number and `<!-- polaris:pr-body -->`
  - every item shows its SHA. Use the same superseded rule as the snapshot (phase 43's `markSuperseded`: grouped by (kind, stage) and registration SHA, plus same-SHA reruns). Share that function rather than reimplementing "newest per (kind, stage)", so the PR and the UI show the same items. The PR shows only the newest current video inline; the UI shows every current one.
  - `.polaris/proof/pr-body.md`, if it exists, overrides the section template
- **Tracker In Review:** comes from phase 31's `in_review` hook.

## Data structures
`PRBody{Markdown string, Attachments []string}`.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - golden tests for the body renderer: an iOS manifest, a tests-only manifest, an empty manifest, round 2
  - handler tests with the fake GitHub: draft creation is idempotent, `push_branch` pushes, publishing twice leaves one PR and the body reflects the latest manifest, `delete_branch` treats an already-deleted branch as success, the comment carries the marker
- **Runtime:** needs P2. A temp order with a registered PNG, MP4 and tests item produces a draft PR that shows each stage's commits, then becomes ready with a playable video, the screenshot and the test table. Also check phase 33's poller here: close the PR on GitHub, and the order becomes cancelled with its branch deleted.
