Back to [[plans/121-driver-pipeline/overview]]

# Phase 11 — Pilot (End-to-End Verification)

**Depends on:** 5, 7.

## Goal
Fly the real app like a user and bring back reviewable proof.

## Changes
- **`pilot`:** adapt pstack's `create-verification-skill` and `maintain-verification-skill`.
- **iOS:**
  - Acquire a simulator lease, then build with ad-hoc signing (reuse verify-ios's `build.sh` and `sim.sh`).
  - Explore and drive with **AXe agent mode**: `--agent`, refs and selectors, checking from the returned capture. Never `sleep` in agent mode.
  - Navigate with the project's feature map when present (Aletheia's `Demos/ScreenMap/screens.json`: nodes and edges, with triggers): path from launch to the target screen.
  - Record the demo with the existing recording and replay scripts (flow file, `batch --file`, ffmpeg compress).
  - Screenshots via `# screenshot:` markers.
  - **Accessibility pass:** controls without labels on the touched screens are findings (pstack gap #12).
  - **A UI change must update the feature map** (add or adjust its nodes and edges), as code.
- **Feature map location (decided after phase 8):** add `[proof] feature_map = "<path>"` to `.polaris/config.toml`, relative to the project root. Empty means search the tracked `*screens.json` files. `polaris proof config --json` reports it, and both `pilot` and `gather` read it from there; `gather` stops running its own `git ls-files '*screens.json'`. Add config and skill tests.
- **Web:** Playwright CLI (`playwright-cli`, chromium), the same proof kinds, driving by accessible name.
- **Proof:** register through `polaris proof add` (demo, screenshot), so it shows live in the UI and on the PR.
- **Report:** in the G4 format: the build (commit), the environment, findings new versus existing, sorted by severity, with stable IDs.
- **Startup check:** warn when the official AXe skill isn't installed, with the fix `axe init --client claude`.

## Tests
- Script tests with fake `axe` and `xcrun`, kept from verify-ios.
- A feature-map path finder test.
- Skills contract tests.
