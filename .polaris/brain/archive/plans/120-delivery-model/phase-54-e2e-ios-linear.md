Back to [[plans/120-delivery-model/overview]]

# Phase 54 — End-to-End Gate B: Linear and iOS (Aletheia Fork)

**Depends on:** 53. **Needs:** P1 (Linear), P3 (Aletheia fork), and the phase 36 capacity note. **Lane:** H. This is the plan's completion gate.

## Goal
Prove the full target experience: Linear tickets become PRs with demo video and screenshots from AXe, test tables from xcresult, and docs updates. They go through rework and approval, land, and Linear moves to Done.

## Changes
No product code. Fix bugs in the area that owns them, with tests. Record the results in `.polaris/brain/codebase/delivery-e2e-ios.md`.

**Setup:**
- the Aletheia fork (P3) with `.polaris/config.toml` holding `[tracker.linear]`, `[github]` and `[proof.ios]` (scheme, workspace)
- two AXe flows in `.polaris/proof/flows/` that use the app's existing accessibility identifiers
- `polaris skills install`
- `LINEAR_API_KEY` exported

**Scenario:**
1. From the Polaris "New issue" dialog, create Linear issue A. Create B directly in Linear. Both are UI changes to the same screen and carry the `polaris` label. Both are claimed (In Progress), get draft PRs and workpad comments. **Check that Linear keeps the `<!-- polaris:workpad -->` marker in the stored comment body** (from the phase 31 review). After a second workpad update, each issue must still have exactly one workpad comment. If Linear strips HTML comments, every upsert would add a new one; switch the marker to a visible one and record that.
2. A's PR has a playable demo video, at least 2 screenshots, an xcresult test table and docs notes. Linear shows In Review.
3. Move A to Rework in Linear with a PR line comment. Round 2 comes back with a fresh video.
4. Approve A from the Polaris board (which moves Linear to Merging). `land` merges it and Linear moves to Done.
5. B is rebased and re-proved, with a new video stamped with the new SHA.
6. No `polaris-*` simulators are left behind (`xcrun simctl list devices`).

## Data structures
None.

## Routing
Review · `claude` · `claude-opus-5-5`

## Verification
- **Static:** the full suite.
- **Runtime:** every step passes, with links to the PRs and issues and screenshots in the brain note. Plan 120 can be archived only when this passes.
