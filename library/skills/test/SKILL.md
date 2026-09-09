---
name: test
description: Tester role. Runs the project's real test suite (xcodebuild test for [proof.ios] projects, go test for Go modules, vitest or jest JUnit output for JS projects), turns the results into the tests proof schema (totals, coverage, coverage change against the base commit, failures with locations), and registers them with polaris proof add --kind tests. Use as the tester agent of an order, or on 'prove the tests pass', 'attach test results'.
---

# Test

Run the order's tests for real and register the result as proof, so the reviewer sees exactly what passed and what failed on this commit. Report results: don't edit code or tests to make them pass, and don't skip or retry failing tests until they pass.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below). They read `state_dir`, `baseline_dir` and `[proof.ios]` from `polaris proof config --json`, and write `tests.json` (the Meta) and `tests.md` (the table) to `<state_dir>/test-proof/$POLARIS_ORDER_ID/`. Every runner records its raw tool output in `raw/` there. Failing tests are results, not script errors: a runner exits non-zero only when it could not produce results.

## 1. Pick the runner

```sh
S=$POLARIS_SKILL_DIR/scripts
R=$("$S/detect.sh")
```

`detect.sh` prints the first match: `xcresult` (`[proof.ios]` configured and an Xcode project present), `gotest` (`go.mod`), `junit` (`package.json` depends on vitest or jest-junit), or `none`.

## 2. Run the tests

Commit everything first: `polaris proof add` stamps the result with HEAD and flags a dirty tree.

- **gotest:** `"$S/gotest.sh"` runs `go test -json -coverprofile ./...`. Pass different packages or flags after `--` only if the project documents them. Give the command a long timeout.
- **junit:** `"$S/junit.sh"` runs vitest (`--reporter=junit`) or jest (`jest-junit`) through the project's package manager. If the project runs its tests some other way, run them with a JUnit reporter and pass `--report <junit.xml>`.
- **xcresult:** tests run on a leased simulator, through the pilot skill's `sim.sh`. Run this as **one** shell command, so the trap always releases it:

  ```sh
  V=$(dirname "$POLARIS_SKILL_DIR")/pilot/scripts
  trap '"$V/sim.sh" down' EXIT
  "$V/sim.sh" up && "$S/xcresult.sh"
  ```

  `xcresult.sh` runs `xcodebuild test -enableCodeCoverage YES -parallel-testing-enabled NO` (parallel testing would clone simulators past Polaris's cap). Never test on the golden simulator.
- **none:** `"$S/none.sh"` records that no test runner was detected.

**When a runner exits non-zero:** a missing tool or an unreadable config is an environment problem: report it with `--blocked`. A build break is not a runner error: `gotest` and `xcresult` list it as a failure.

## 3. Check

Read `tests.md`. Failures come first, with their location and the first line of their message; full messages are in `tests.json`. Check the totals are plausible for the project: a suite that normally has hundreds of tests reporting 3 means the wrong packages ran.

## 4. Register and report

`"$S/register.sh"` runs `polaris proof add tests.md --kind tests --title "Tests: <n> passed, <m> failed" --meta-json tests.json`. Check it with `polaris proof list`, then register your report with `polaris agent report --summary <file>`: the runner, the totals, and each failure with its location.
