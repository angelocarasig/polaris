---
name: test
description: Runs the project test suite and registers the results as proof.
schedule: "After execute in every order, to prove the change passes the tests"
stage_kind: proof
---

# Test

Run the project's test suite on the order branch and register the results, so the reviewer sees them in the PR. As a `proof` stage, this runs again after every rework round and rebase.

## Steps

1. Run the test commands for the project (for example `go test ./...` or `npm test`).
2. Outside the worktree, write a short markdown summary (`tests.md`) and its metadata (`tests.json`):
   ```json
   {"passed": 41, "failed": 1, "skipped": 0, "duration_s": 12.4, "coverage_pct": 78.5,
    "failures": [{"name": "TestHealthz", "message": "want 200, got 500", "file": "server/healthz_test.go", "line": 18}]}
   ```
3. Register them: `polaris proof add tests.md --kind tests --title "Tests: 41/42 passed" --meta-json tests.json`.
4. If tests fail because of this order's change, fix the cause, commit, and run the suite again. Don't skip or loosen tests.
