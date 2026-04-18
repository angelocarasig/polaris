Back to [[plans/120-delivery-model/overview]]

# Phase 29 — `Tracker` Interface and Local Tracker (Delete Adapter Scripts)

**Depends on:** 19, 21. It waits for 19 because both touch the loop's dependencies and `cook_completion.go`. **Lane:** E1 (29 → 30 → 31).

## Goal
Replace the shell adapter system with a typed `Tracker` interface, and ship a `local` implementation backed by `.polaris/todos.md`, so projects without Linear keep working and can still be reviewed.

## Changes
- **New `tracker/tracker.go`:** the interface:
  - `ListEligible(ctx) ([]Issue, error)`
  - `Get(ctx, keys []string) ([]Issue, error)`
  - `Transition(ctx, ref, IssueState) error`
  - `UpsertWorkpad(ctx, ref, markdown) error`
  - `AttachLink(ctx, ref, url, title) error`

  `ErrNotFound`, `ErrRateLimited{RetryAt}` and `ErrUnauthorized` are its errors.
- **New `tracker/local/`:**
  - ports `adapters/main.go` (not the shell `defaults/adapters` scripts), which already handles `next-id`, sections, `#tags`, estimates and plan links
  - reads `Layout.Todos`; plan references resolve to `.polaris/brain/plans/<id>/overview.md`
  - `Transition` to `done` ticks `[x]`; other states (`in_progress`, `in_review`, `merging`, `rework`, `blocked`, `cancelled`) are saved in `.polaris/state/tracker-local.json` as `{key: {state, changed_at}}` and merged in by `Get`, which fills `Issue.StateChangedAt`
  - you approve or rework a local issue by editing that file, or (after phase 45) with the Polaris UI buttons
  - workpad and link calls do nothing
  - **no Add or Edit:** the `todo` and `refine` skills keep editing the file directly
- **`mise/types.go:59`** and **`mise/builder.go:14,23,35,42-58,133-141`:** `Brief.Backlog` becomes `[]tracker.Issue`. The JSON key stays `backlog`, and `mise` drops `done` and `cancelled` issues.
- **`loop/types.go:140-155`, `loop/defaults.go:84`, `loop/loop.go:38-47`:** replace `AdapterRunner` and `Deps.Adapter` with `Deps.Tracker tracker.Tracker`, built from config (`local` unless `[tracker.linear]` is set; see phase 30).
- **`loop/cook_completion.go:344-349`:** replace the `done` adapter call with `l.deps.Tracker.Transition(ctx, ref, IssueDone)`. Delete `isMissingAdapter` (`loop/util.go:105`), `hasSyncWarnings` (`:122`), `emitSyncWarnings` (`loop_cycle_pipeline.go:366`) and the "ADAPTER WARNINGS" prompt text (`loop/schedule.go:291,323`). Phase 31 moves the done transition into an effect.
- **Config:**
  - remove `[adapters]` (`config/types_defaults.go:16,26,129-134,173,200-210`, `config/parse.go:108-135`, `config/diagnostics.go:79-135`)
  - add a `removedFieldWarning` case at `config/parse.go:179`: "adapters config was removed; the backlog is .polaris/todos.md or [tracker.linear]"
  - delete `DiagnosticCodeAdapter*` and `NoBacklogAdapter`
- **Delete the missing-script repair flow:** `main.go:65-260` (`splitMissingScriptDiagnostics`, `buildRepairPrompt`, `startRepairSession`) and `RepairPromptKindMissingScripts` in `start_boundary.go:22`.
- **Delete** `adapter/`, `adapters/`, `defaults/adapters/` and `defaults_adapters_test.go`, then update:
  - `config/config_test.go:44-386,610-670`
  - `main_test.go:88-360`
  - `mise/builder_test.go:36,116,147`
  - `loop/loop_test.go:66-77` (`fakeAdapterRunner` becomes a `fakeTracker`)
  - `loop/fixture_test.go:57`
  - `e2e/helpers_test.go:161-210`, `e2e/smoke_test.go:190,435,526`
  - `startup/integration_test.go`
  - `internal/schemadoc/specs.go:44-47`
  - the `backlog` rows in `generate/skill_polaris.go:123,130`
  - `.polaris/config.toml` (remove `[adapters.backlog]`)
- **Fixtures:** the 27 `loop/testdata` mise inputs with a `backlog` key change `"status":"open"` → `"state":"todo"` and `"done"` → `"done"`. Re-hash them, and explain in the commit.
- **`library/skills/schedule/SKILL.md:37,39,47`** (moved there in phase 37):
  - the field names follow the new `Issue` JSON
  - delete the nonexistent `polaris adapter run backlog add` reference
  - infrastructure orders use a slug ID, and standalone orders have no tracker effect

Docs and `INSTALL.md` are left to phase 52.

## Data structures
- `Issue{Key, ID, Title, Description, State IssueState, StateChangedAt time.Time, Labels[], Priority int, BlockedBy[]string, URL, Plan, Meta map[string]string}`. JSON in mise: `id` (= Key, used as the order ID), `tracker_id`, `title`, `description`, `state`, `labels`, `priority`, `blocked_by`, `url`, `plan`, `meta`. Local `meta` holds `section` and `estimate`.
- `IssueState`: `todo`, `in_progress`, `in_review`, `merging`, `rework`, `blocked`, `done`, `cancelled`, `other`.

## Routing
Architecture / judgment · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go test ./... && pnpm run fixtures:loop && pnpm run fixtures:hash && pnpm generate` with no diff
  - local tracker tests: parsing (sections, tags, plans, next-id), transitions (`done` ticks the box; `rework` is saved and `Get` returns it), running the same write twice changes nothing
  - `git grep -n -E 'adapter\.|AdapterRunner|backlog-sync' -- '*.go'` returns nothing
- **Runtime:** in a temp repo with `.polaris/todos.md` holding two items, `go run . start --once` writes a `mise.json` that has both items.
