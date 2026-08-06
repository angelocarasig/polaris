Back to [[plans/121-driver-pipeline/overview]]

# Phase 8 — Gatherer and Design Reviewer

**Depends on:** 7.

## `gather` (gatherer)
Adapt pstack's `blast-radius`, `how` and `why`. Output `gather.md` with:
- the affected code, with paths and symbols
- **good examples to copy**: name the clean pattern, and never point at legacy code
- existing docs and tests
- relevant git history and past PRs
- outside research (official docs only; mark anything unverified)
- the feature-map screens involved (`screens.json` when present)
- open questions

It never writes product code.

## `review-design` (reviewer, design pass)
Adapt pstack's `architect`, `interrogate` and `statechart`, plus cardea's `panel`. Output `design-review.md` with:
- feasibility
- the recommended approach: **scalable, SOLID**, through the project's existing APIs. If the right fix needs an API change, say so (talk C2).
- gotchas
- a **state chart** (Mermaid `stateDiagram-v2`) of the intended behaviour from the user's point of view
- the **panel verdict**: three persona subagents (ux-designer, average user, power user) run in parallel on UI-facing changes, merged into one table, as cardea's `panel` does
- the tests and proof the change needs

## Tests
Skills contract tests: frontmatter, required sections, and the needles the report must contain.
