---
name: test-proof
description: Tests proof stage. Runs the project's real test suite (xcodebuild test for [proof.ios] projects, go test for Go modules, vitest or jest JUnit output for JS projects), turns the results into the tests proof schema (totals, coverage, coverage change against the base commit, failures with locations), and registers them with polaris proof add --kind tests. Use as the proof stage after verify-ios, or after execute when the project has no UI proof, or on '/test-proof', 'prove the tests pass', 'attach test results'.
schedule: "Follow-up stage after verify-ios, or after execute when the project has no UI proof"
stage_kind: proof
---

# Test Proof

Run the order's tests for real and register the result as proof, so the reviewer sees exactly what passed and what failed on this commit.

Operate fully autonomously. Never ask the user. This is a proof stage: it runs again after every rework round, and it **reports** results. Don't edit code or tests to make them pass here, and don't skip or retry failing tests until they pass.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below). They read `state_dir`, `baseline_dir` and `[proof.ios]` from `polaris proof config --json`, and write `tests.json` (the Meta) and `tests.md` (the table) to `<state_dir>/test-proof/$POLARIS_ORDER_ID/`. Every runner records its raw tool output in `raw/` there. Failing tests are results, not script errors: a runner exits non-zero only when it could not produce results.

## 1. Pick the runner

```sh
S=$POLARIS_SKILL_DIR/scripts
R=$("$S/detect.sh")
```

`detect.sh` prints the first match: `xcresult` (`[proof.ios]` configured and an Xcode project present), `gotest` (`go.mod`), `junit` (`package.json` depends on vitest or jest-junit), or `none`. Use what it prints.

## 2. Run the tests

Commit everything first: `polaris proof add` stamps the result with HEAD and flags a dirty tree.

- **gotest:** `"$S/gotest.sh"` runs `go test -json -coverprofile ./...`. Pass different packages or flags after `--` only if the project documents them (for example `"$S/gotest.sh" -- -tags integration ./...`). Give the command a long timeout; a full suite can take minutes.
- **junit:** `"$S/junit.sh"` runs vitest (`--reporter=junit`) or jest (`jest-junit`) through the project's package manager. If the project runs its tests some other way, run them with a JUnit reporter yourself and pass `--report <junit.xml>`. Coverage comes from `coverage/coverage-summary.json` when the run writes one, or `--coverage-summary <file>`.
- **xcresult:** tests run on the order's own simulator, which verify-ios's `sim.sh` manages. Run this as **one** shell command, so the trap always deletes the simulator:

  ```sh
  V=$(dirname "$POLARIS_SKILL_DIR")/verify-ios/scripts
  trap '"$V/sim.sh" down' EXIT
  "$V/sim.sh" up && "$S/xcresult.sh"
  ```

  `xcresult.sh` runs `xcodebuild test -enableCodeCoverage YES -parallel-testing-enabled NO` (parallel testing would clone simulators past Polaris's cap) into `<state_dir>/derived/$POLARIS_ORDER_ID/tests.xcresult`, signed as `[proof.ios] signing` says (ad hoc by default, so a test host that needs App Group entitlements can launch), then reads it with `xcresulttool get test-results summary|tests` and `xccov view --report --json`. If verify-ios is not installed, lease a simulator with `polaris sim acquire --wait`, pass `--destination 'platform=iOS Simulator,id=<udid>'`, and `polaris sim release <lease>` afterwards; never test on the golden simulator.
- **none:** `"$S/none.sh"` records that no test runner was detected.

**When a runner exits non-zero:** read the error it prints. A missing tool or an unreadable config is an environment problem: fail the stage with that message. A build break is not a runner error: `gotest` and `xcresult` list it as a failure.

## 3. Check

Read `tests.md`. Failures are listed first, with their location and the first line of their message; full messages are in `tests.json`. Check the totals are plausible for the project (a suite that normally has hundreds of tests reporting 3 means the wrong packages ran). `coverage_delta_pct` appears only when `<baseline_dir>/<base-sha>.json` exists for the commit this branch is based on; `land` writes it after each merge. Its absence is normal.

## 4. Register

```sh
"$S/register.sh"
```

It runs `polaris proof add tests.md --kind tests --title "Tests: <n> passed, <m> failed" --meta-json tests.json`. Check it with `polaris proof list`.

## 5. Finish

```sh
polaris event emit --session $POLARIS_SESSION_ID stage_yield --payload '{"message": "Tests: <n> passed, <m> failed, <k> skipped (<runner>)"}'
```

Name the failing tests in the message when there are any, so the next stage sees them.
