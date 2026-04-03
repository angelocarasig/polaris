Back to [[plans/120-delivery-model/overview]]

# Phase 43 — UI: Delivery Data in the Snapshot (Added Alongside, Nothing Removed)

**Depends on:** 21, 25, 26, 28. It runs after 26 because both edit `snapshot_builder.go`. **Lane:** G1.

## Goal
The UI receives everything a PR-style review and the workpad need. This phase only **adds** data. `pending_reviews` and its UI keep working until phase 45 replaces them.

## Changes
- **Tooling:**
  - `go get -tool github.com/gzuidhof/tygo`
  - change the directive in `internal/snapshot/types.go:3` to `go tool tygo generate --config ../../tygo.yaml` (adjust the path)
  - make `pnpm --filter polaris-ui generate:types` run it. tygo isn't installed today, so nothing regenerates the types.
- **`internal/projection/types.go`** and **`internal/snapshot/types.go`:**
  - add `Delivery *DeliveryView` to `OrderProjection` and `snapshot.Order`
  - add `Kind`, `ReviewRound`, `StartedAt` and `CompletedAt` (from the last attempt) to `snapshot.Stage`
- **`internal/snapshot/snapshot_builder.go`:** fill these in from canonical state, plus the proof manifest read from `Layout.ProofState(order)/manifest.json`.
  - **Out-of-date proof, computed on the server:** an item is `Stale` if `git diff --name-only <item.SHA> <HeadSHA>` in the order worktree touches anything other than `*.md` or `.polaris/brain/**`. That way, later commits from `docs` and `reflect` don't mark everything stale.
  - Only the newest item per (kind, stage) is `Current`. Older ones are marked `Superseded`.
  - **Issue title and state:** from the `mise.json` backlog entry with the matching key. If there isn't one, fall back to the order title and `Delivery.LastExternalState`.
- **Regenerate** `ui/src/client/generated-types.ts`.

## Data structures
`DeliveryView`:
- `Branch`, `BaseSHA`, `HeadSHA`
- `PR{Number, URL, Draft}`
- `Issue{Key, Title, State, URL}`
- `ReviewRound`, `LastLandError`
- `Proof[]{ID, Kind, Title, Caption, URL, SHA, Stage, Meta, Stale, Superseded}`, where `URL` is `/api/proof/<order>/<file>` (phase 44)

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `go test ./internal/...`
  - snapshot fixtures re-recorded with `POLARIS_SNAPSHOT_FIXTURE_MODE=record go test ./internal/snapshot -run TestSnapshotDirectoryFixtures && pnpm fixtures:hash:sync`, explained in the commit
  - `pnpm --filter polaris-ui typecheck && pnpm --filter polaris-ui test`
  - a staleness test on a temp repo: a docs-only commit isn't stale, a code commit is
- **Runtime:** for a live `in_review` order, `curl localhost:<port>/api/snapshot | jq '.orders[] | select(.delivery)'` shows the view with proof URLs.
