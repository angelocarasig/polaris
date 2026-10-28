Back to [[plans/121-driver-pipeline/overview]]

# Phase 12 — Tester and Profiler

**Depends on:** 7.

## `test` (tester)
Adapt pstack's `tdd` and `principle-test-behavior-not-implementation`, and test-proof's runners.
- Writes the missing tests for the changed behaviour.
- Runs the suite:
  - `xcodebuild test` with `-parallel-testing-enabled NO` and its own derived data, parsed from xcresult
  - `go test -json`
  - vitest or jest JUnit
- Registers `--kind tests` proof: totals, coverage and the change against the base, and failures with locations.
- **Optional heavier modes** the driver can ask for in the brief (talk F6/F8): property-based, fuzz, mutation.

## `profile` (profiler)
Adapt pstack's `benchmark-checklist`.
- Measures the metrics named in the brief (launch, scroll, memory or a function benchmark) at the base commit and at head, with the same method and repetitions.
- Registers `--kind perf` proof: a table with the change, and regressions over threshold flagged.
- **New proof kind `perf`:** schema, manifest, PR body section and UI.

## Tests
- The xcresult and JUnit parsers, kept.
- The perf manifest schema and its PR rendering.
- Skills contract tests.
