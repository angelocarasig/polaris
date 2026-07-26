Back to [[plans/120-delivery-model/overview]]

# Phase 39 — `test-proof` Skill

**Depends on:** 28, 37, 38 (for `[proof.ios]`). **Lane:** F.

## Goal
Test results as their own proof: a structured result (`tests` Meta schema from phase 28) from real test runs, registered with `--kind tests`.

Use the `skill-creator` skill.

## Changes
- **New `library/skills/test-proof/SKILL.md`:** frontmatter `stage_kind: proof` and `schedule: "Follow-up stage after verify-ios, or after execute when the project has no UI proof"`.
- **The runner is chosen from the project:**
  - an Xcode project with `[proof.ios]` → `xcresult.sh`
  - a `go.mod` file → `gotest.sh`
  - a JUnit config (jest or vitest) → `junit.sh`
  - otherwise, register a `tests` item with `Meta.note = "no test runner detected"`
- **`scripts/xcresult.sh [--from-json <dir>]`:**
  - `xcodebuild test … -resultBundlePath $STATE/derived/$ORDER/tests.xcresult -enableCodeCoverage YES`
  - `xcrun xcresulttool get test-results summary --path … --compact` and `get test-results tests --path … --compact`
  - `xcrun xccov view --report --json …`
  - `jq` turns these into the `tests` Meta JSON
  - `--from-json` reads recorded tool outputs instead, for tests
- **`scripts/gotest.sh` and `scripts/junit.sh`:** produce the same JSON from `go test -json ./...` or from a JUnit XML file.
- **Coverage delta:** computed only if `<baseline_dir>/<base-sha>.json` exists (from `polaris proof config --json`); otherwise left out. After a merge, `land` (phase 41) writes the baseline.
- **Then:** `polaris proof add tests.md --kind tests --meta-json tests.json`, where `tests.md` is a readable table with failures first.

## Data structures
The `tests` Meta schema (phase 28): `{passed, failed, skipped, duration_s, coverage_pct, coverage_delta_pct?, failures:[{name, message, file, line}]}`.

## Routing
Skill creation · `claude` · `claude-opus-5-5`

## Verification
- **Static:**
  - `shellcheck`
  - `library/skills/skills_test.go` runs each script with `--from-json` against recorded fixtures in `library/skills/test-proof/testdata/` and compares the JSON and markdown with golden files
  - skipped if `jq` is missing
- **Runtime:** on this repo, `gotest.sh` produces correct totals. On the iOS app (P3), with one test deliberately failing, the failure is listed first.
