Back to [[plans/120-delivery-model/overview]]

# Phase 28 — Proof Manifest and the `polaris proof` CLI

**Depends on:** 4, 27. **Lane:** D. It must land before phase 34 (publish) and phase 43 (UI types).

## Goal
Agents register proof through a tool, not a prompt convention. The manifest drives the PR body, the review UI and the out-of-date proof check. The CLI writes **no** canonical state.

## Changes
- **New `proof/manifest.go`** (package `proof`):
  - the manifest model, with atomic append and read of `Layout.ProofState(order)/manifest.json`
  - locking: flock with retry for up to 5s, then `filex.WriteFileAtomic`
  - media is copied in as `<itemID><ext>`, so names never collide
- **New `cmd_proof.go`:**
  - **`polaris proof add <file> --kind video|screenshot|tests|docs|quality --title … [--caption …] [--meta-json <file|->] [--stage <task_key>]`**
    - reads `POLARIS_ORDER_ID`; if it's missing, fails with "run inside a Polaris session"
    - resolves `<file>` against `App.CallerWD` (phase 27)
    - stamps `git -C $POLARIS_WORKTREE rev-parse HEAD`, and sets `Meta.dirty = true` if the tree is dirty
    - `--stage` defaults to `POLARIS_TASK_KEY`
    - enforces size limits: video ≤ 10 MB, image ≤ 10 MB; the error suggests the ffmpeg command from `library/skills/verify-ios`
    - for `docs` and `quality`, `<file>` is a markdown file
  - **`polaris proof list [--order]`** prints the manifest.
  - **`polaris proof config --json`** prints `{ios: [proof.ios] or null, flows_dir, state_dir, proof_dir, baseline_dir}` for skill scripts that can't parse TOML:
    - `state_dir` = `Layout.State`
    - `proof_dir` = `ProofState($POLARIS_ORDER_ID)`
    - `baseline_dir` = `state/proof-baseline/`, a separate folder so it can't collide with an order ID

    The `ios` section arrives in phase 38, and `null` is fine until then. Scripts use these values instead of a `$STATE` variable.
- **Registration:**
  - add `proof` to `cmdmeta.Commands()`
  - `root.AddCommand(newProofCmd(&app))` in `root.go:69`
  - add it to the expected list in `root_test.go:14`
  - add it to the rows of `generate/skill_polaris.go`, then run `pnpm generate`

## Data structures
- `Manifest{OrderID, Items[]}`
- `ProofItem{ID, Kind, Title, Caption, File, SHA, Stage, CreatedAt, Meta map[string]any}`

The `Meta` schemas used by the UI and the PR body:
- **tests:** `{passed, failed, skipped, duration_s, coverage_pct, coverage_delta_pct?, failures:[{name, message, file, line}]}`
- **docs:** `{files:[{path, summary}]}`
- **any kind:** `dirty`

## Routing
Implementation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - tests for two `add` calls running at once (both items kept)
  - the size limit
  - SHA stamping and the dirty flag, on a temp git repo
  - a missing `POLARIS_ORDER_ID`
  - a relative file argument resolved from the caller's working directory
  - `root_test` and `pnpm generate` show no diff
- **Runtime:** in a dispatched test stage, `polaris proof add demo.png --kind screenshot --title X` writes the file and the manifest entry under the main project's `state/proof/<order>/`.
