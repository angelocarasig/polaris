Back to [[plans/120-delivery-model/overview]]

# Phase 52 — Docs, Examples and Architecture Sweep

**Depends on:** every product phase (1–51). **Lane:** H.

## Goal
Every description of how Polaris works matches the new model, so nothing reads like a patch on top of the old one.

**This is a declared mechanical exception:** many files, each edited independently.

## Changes
- **`docs/`** (20 markdown files: 4 at the root, 7 in concepts, 5 in cookbook, 4 in reference):
  - **concepts:** scheduling, modes (supervised now means a PR review gate), `adapters.md` becomes `tracker.md`, skills (`stage_kind`, `library/skills`)
  - **reference:** `configuration.md` gains `[tracker.linear]`, `[github]`, `[proof.ios]` and `[polling]`, and loses `[adapters]` and `group`; `cli.md` gains `proof`, `migrate` and `skills install`
  - **getting started:** the `.polaris/` layout, Linear setup (custom Merging and Rework states, the `polaris` label, `LINEAR_API_KEY`), gh 2.99 or newer, AXe install
  - **cookbook examples**
  - **`docs/.vitepress/config.ts`:** remove the `poteto.github.io` base and links
- **`INSTALL.md`:** rewrite for the new layout, with no `poteto` references.
- **Stale adapter references (from the phase 29 review):**
  - `docs/concepts/scheduling.md:24`
  - `INSTALL.md:132,153`
  - `library/skills/quality/SKILL.md:74` ("file as backlog items via the backlog adapter")
  - `library/skills/schedule/references/examples.md`
  - the commented `[routing.tags.urgent]` example in `.polaris/config.toml`, a removed field
- **Merge-queue and `merging` references left by phase 26:**
  - `docs/concepts/scheduling.md:76,165`
  - `docs/concepts/modes.md:11`
  - `docs/reference/glossary.md:17`
  - `generate/skill_polaris.go:34` ("Merge — completed work merges back to main"); regenerate afterwards
- **Dead code left by phase 29, to delete if still unused:**
  - `LoopEventSyncDegraded` / `SyncDegradedPayload` and the `sync.degraded` cases in `mise/builder.go` and `internal/snapshot/feed_events.go`
  - `config.DiagnosticSeverityRepairable` and `ValidationResult.Repairables()`
  - `FailureClassBackendRecoverable`
  - the test-only `loop/orders.go` helpers `dispatchableStages` and `cancelOrder`
  - from phase 26: `worktree.App.HasUnmergedCommits`, and the stale `"merging"` case in `loop/integration_test.go` `normalizeCanonicalStageStatus`
- **Leftover review controls (from the phase 45 review):** `.polaris/brain/architecture.md` (around line 200) still lists `merge` and `reject` as controls. Phase 45 removed them; the review actions are now `review-approve`, `review-rework`, `review-close` and `retry-publish`.
- **Skill config gaps (from the phase 41 review):** `polaris proof config --json` doesn't expose `[github].remote` or the base branch, so the `land` and `resolve` skills hard-code `origin`. Add `remote` and `base` fields, and update both skills to read them.
- **Sprites runtime (from the phase 26 review):** delivery orders reject the sprites runtime only at completion, after the session has already run. Add a config diagnostic (warning) when `runtime.default = "sprites"`, saying delivery orders need the process runtime, and document it.
- **`examples/minimal` and `examples/multi-skill`:** convert to `.polaris/config.toml`, `.polaris/todos.md` and `.polaris/skills`. Add **`examples/ios-linear/`** showing `[tracker.linear]` and `[proof.ios]` plus a sample AXe flow. Add a Go test that parses every example config.
- **`.polaris/brain/architecture.md`:** rewrite the data-flow, merge and review sections for delivery, using `claude-opus-5-5`.
- **"How Polaris Works" explainer:** it's a published claude.ai page (artifact `d98eacbc-2327-493b-93e9-ad9592ce0109`), not a repo file. Hand back a short list of the sections to change so the orchestrating session republishes it. Subagents don't publish.

## Data structures
None.

## Routing
Scaffolding · `claude` · `claude-sonnet-5-5` (architecture.md: `claude-opus-5-5`)

## Verification
- **Static:**
  - `pnpm docs:build` succeeds; VitePress fails on dead links
  - `git grep -n -E '\.polaris\.toml|\.worktrees|adapters\.backlog|"group"|poteto\.github\.io' -- docs INSTALL.md examples` returns nothing
  - the example-config test passes
- **Runtime:** follow `docs/getting-started.md` in an empty repo with the local tracker, and a todo gets scheduled.
