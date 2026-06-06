Back to [[plans/120-delivery-model/overview]]

# Phase 53 — End-to-End Gate A: Local Tracker on a Go Repo

**Depends on:** 1–52. **Needs:** P2 (sandbox GitHub repo). **Lane:** H.

## Goal
Prove the core loop without Linear or iOS: local tracker, PR proof from `test-proof` and `docs`, rework, approve, land, and the reaction when `main` moves.

## Changes
No product code. Fix any bug found in the area that owns it, with a test; don't work around it in the scenario. Record the results in `.polaris/brain/codebase/delivery-e2e-local.md`, with PR links and screenshots.

**Scenario** (in the P2 sandbox repo, a small Go module with tests, `[github]` configured, local tracker):
1. Add two items to `.polaris/todos.md`, A and B, both editing the same file. Within one poll both are claimed and both get draft PRs.
2. Check progress in three places: `tracker-local.json`, the draft PR commits, and the Polaris board and workpad.
3. A reaches review. The PR has a tests table (from `go test -json`), docs notes and quality notes, each stamped with the head SHA, and the Polaris review page matches.
4. Request changes on A from the Polaris UI with a line comment on GitHub. `revise` fixes it, the proof refreshes, and round 2 is back in review.
5. Approve A from the Polaris UI. `land` squash-merges and A is completed.
6. B is rebased or resolved, its proof is redone with the new base SHA, and it's back in review.
7. Restart Polaris after A's `land` session starts and before `gh pr merge`. Polaris recovers with exactly one PR per order, one merge and no duplicate effects.

**Checks carried from earlier reviews (deferred runtime checks):**
- **Phase 33:** close a PR on GitHub. The order becomes cancelled and its branch is deleted. A Rework set while the PR read fails waits for the next successful read.
- **Phase 34:** `UploadedLinks` pairs attachment URLs with the right titles in the workpad. The PR body plays the video inline.
- **Phase 35:** `main` moving while B is in review rebases B and refreshes its proof.
- **Phase 41:**
  - force a land failure (for example, a failing CI check) and confirm the order returns to `in_review` with `LastLandError`
  - check that `resolve`'s quality note isn't wrongly marked superseded by later proof commits

## Data structures
None.

## Routing
Review · `claude` · `claude-opus-5-5`

## Verification
- **Static:** the full suite from the overview's Verification section.
- **Runtime:** every scenario step passes, with evidence in the brain note.
