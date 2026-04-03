Back to [[plans/120-delivery-model/overview]]

# Phase 5 — Runtime Dir: Core Callers (and the Tests They Break)

**Depends on:** 4. **Lane:** A (5 → 6 → 7 → 10).

## Goal
Runtime state moves from `.polaris/` to `.polaris/state/` for the core paths. Every consumer below these sites takes `runtimeDir` as a parameter, so the downstream code follows. **This phase must also update every test it breaks.** `go test ./...` and `fixtures:loop` must pass at the end.

## Changes
- **Construction sites:** `app_helpers.go:28` (`App.RuntimeDir()`), `loop/loop.go:34` and `mise/builder.go:33` build the dir from `paths.New(root).State`.
  - The loop fsnotify watcher (`loop.go:357`) watches `state/`, never `.polaris/`.
  - `cmd_reset` follows automatically: `RemoveAll(runtimeDir)` at `cmd_reset.go:48` now deletes only `state/`, and its lock check (`:32`) moves with it.
- **Recovery regex:** `runtime/process_recover.go:111` matches `from \.polaris/mise\.json\.`. That would stop matching once the path is `state/mise.json`, and schedule sessions would no longer be recognised on recovery. Change it to `from .*\.polaris/state/mise\.json\.`, and update `loop/loop_test.go:1101`.
- **Prompt text:** `loop/schedule.go:288`, `loop/builtin_bootstrap.go:38,44` and `.agents/skills/schedule/SKILL.md:3,9,87` change to `.polaris/state/...`.
- **Tests:** about 265 test sites build `filepath.Join(dir, ".polaris")` and pass it as the runtime dir (e.g. `loop/fixture_test.go:145`, `internal/snapshot/fixture_test.go:48`, `loop/order_audit_test.go:23`). Change them to `paths.New(dir).State`.
  - Fixture data on disk stays the same until phase 13: `ApplyRuntimeSnapshot` keeps stripping the `.polaris/` prefix and copying into the runtime dir it's given.

This is a mechanical exception to the 3-file rule, limited to the test updates this phase causes.

## Data structures
None new.

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go test ./... && pnpm run fixtures:loop && pnpm run fixtures:hash`
  - a new test in `cmd_reset_test.go` asserts that `polaris reset` leaves `.polaris/config.toml` (once it exists) and `.polaris/skills/` untouched
- **Runtime:** in a temp git repo, `go run . start --once` writes `mise.json` and `orders.json` under `.polaris/state/`, and nothing at the top level of `.polaris/` except `state/`.
