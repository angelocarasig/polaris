Back to [[plans/120-delivery-model/overview]]

# Phase 1 — Archive Upstream Backlog

**Depends on:** nothing. **Lane:** 1 (`brain/` only), can run in parallel with phases 2–4.

## Goal
Remove upstream noodle's roadmap so nothing schedules it any more, and so plan 115 can't compete with this plan.

## Changes
- **Archive plans:** move `brain/plans/` 115, 119, 69, 84, 86, 88, 90 and 96-101 into `brain/archive/plans/`. Keep 120.
- **Rewrite wikilinks:** everywhere in `brain/` except `plans/120-*`, change `[[plans/<id>-` to `[[archive/plans/<id>-` for the moved plans. This touches about 66 files, including links inside the archived plans and `brain/codebase/*.md`.
- **Plan 115:** add this note to its overview: "Phase 7 (legacy deletion) folded into plan 120, phases 16–19."
- **`brain/todos.md`:**
  - move every open upstream item into a new `brain/archive/upstream_todos.md`
  - set the frontmatter to `priority: [120]` and drop the old priority comment lines
  - keep only the `## Delivery Model` section with item 120
  - keep `<!-- next-id: 121 -->`
- **`brain/plans/index.md`:** list only plan 120 as active.
- **`brain/archive/plans/index.md`:** add the moved plans unchecked (`- [ ]`), under a heading `## Archived upstream (not done)`.

## Data structures
None.

## Routing
Scaffolding · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:**
  - every `[[...]]` link in `brain/plans/index.md`, `brain/todos.md` and `brain/archive/plans/index.md` resolves to an existing file
  - `grep -rn '\[\[plans/1\(15\|19\)' brain/ --include=*.md | grep -v archive/plans/` returns nothing
- **Runtime:**
  - `go run adapters/main.go backlog-sync` prints exactly one item, id 120
  - remove the leftover agent worktree with `polaris worktree cleanup 115-0-quality --force` (branch `115-0-quality`)
