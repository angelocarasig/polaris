Back to [[plans/120-delivery-model/overview]]

# Phase 13 — Fixture Validator and Fixture Data Move (One Commit)

**Depends on:** 7, 9, 10 (the ends of Lanes A and B), plus 3, 11 and 12. **Lane:** serial.

## Goal
Convert the fixture tooling and every fixture folder to the new layout in **one commit**, so `fixtures:loop` is never broken between commits.

**Phase-size exception:** this touches about 34 fixture folders plus the fixturedir package. It's mechanical, has one purpose and is checked by tooling.

## Changes
- **`internal/testutil/fixturedir/fixturedir_discover.go:202-244`:** a fixture root, or a `state-XX` folder, may contain `.polaris/config.toml` and `.polaris/state/**`. `.polaris.toml` is no longer accepted (clean break).
- **`internal/testutil/fixturedir/runtime.go:17-20`:** `ApplyRuntimeSnapshot` copies only `.polaris/state/**` into the runtime dir. `.polaris/config.toml` is read as config, never copied. Check `Layout.BaseConfigPath` at `loop/fixture_test.go:180`.
- **`internal/testutil/fixturedir/fixturedir_expectedmd.go:249`:** the hint "run `polaris fixtures sync`" names a command that doesn't exist. Change it to `pnpm fixtures:hash:sync`.
- **Fixture data:**
  - 21 `loop/testdata` fixtures: `.polaris.toml` → `.polaris/config.toml`, and `.polaris/<runtime files>` → `.polaris/state/<runtime files>`
  - 8 `internal/snapshot/testdata` fixtures: the same runtime-file move

  Then re-sync the hashes with `pnpm run fixtures:hash:sync`. `examples/*/.polaris.toml` are left to phase 52.

## Data structures
None.

## Routing
Scaffolding · `claude` · `claude-sonnet-5-5`

## Verification
- **Static:**
  - `go test ./... && pnpm run fixtures:loop && pnpm run fixtures:hash`
  - `go vet -tags e2e ./e2e/`: e2e tests are behind a build tag, so `go test ./...` skips them
  - `find loop/testdata internal/snapshot/testdata -name .polaris.toml` returns nothing
- **Runtime:** none.
