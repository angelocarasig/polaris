---
name: test
description: Tester role. Writes the tests an order's change is missing, each asserting behaviour a user of the code can observe and shown to fail at the base commit, then runs the project's real test suite (xcodebuild test for [proof.ios] projects, go test for Go modules, vitest or jest JUnit output for JS projects) and registers the results (totals, coverage and its change against the base, failures with locations) with polaris proof add --kind tests. Use as the tester agent of an order, step 5 of the drive pipeline, or on 'prove the tests pass', 'attach test results'.
---

# Test

Cover the change with tests that would catch it breaking, then run the order's tests for real and register the result, so the reviewer sees exactly what passed and what failed on this commit. You write and commit tests only: you never edit product code, and you never edit a test to make it pass.

Scripts live in `$POLARIS_SKILL_DIR/scripts/` (`S` below).

**Long commands and waiting.** No foreground command runs over 8 minutes. A test suite, a build or a fuzz run that may take longer runs as a job: `polaris job run --name <name> -- <command>`, then `polaris job wait <name>` as one Bash call with `timeout: 600000`, again while it exits 3 (still running). It prints the end of the output and exits 0 when the job succeeded. **Never `sleep` to wait** for a job, a lease or a log. Your own logs and temp files go in `$POLARIS_SCRATCH`, never in `/tmp`.

## 1. Read

Your brief, and the change: `B=$(polaris proof config --json | jq -r '.order_base')`, then `git diff "$B"...HEAD`. List the behaviours it adds or changes, and the existing tests that cover the code around them.

## 2. Write the missing tests

A test is a claim about what users of the code can observe through its interface. Assert what the code's users can observe: return values, the errors callers branch on, state they can read back, effects on outside systems. A private helper, the order of internal calls and intermediate data are implementation.

Judge every test you write or keep against two edits:

- **Break the behavior:** a wrong value, an effect skipped or doubled. The test must fail. If it still passes it proves nothing; the usual causes are a loose assertion, an expected value computed by the code under test, and an assertion on data the test built itself.
- **Change the internals:** keep every observable result. The test must still pass; if it fails, it is pinned to the implementation.

Drive the code through its public interface with a concrete input, and derive the expected value from the requirement. Pair "this never happens" with a case where it does. Assert the error type callers branch on, not its message. Follow the nearest existing tests of that code for helpers and style.

Prefer no new test over a bad test: one that mostly tests mocks, pins implementation, depends on timing or global state, or needs heavy infrastructure for a small behaviour. Then name the closest executable check you ran instead, in your report.

Never weaken an existing assertion, and never change a test to match the code. An existing test the change breaks is a failure to report, not to fix.

**A new test must fail at the base commit** when it covers behaviour the change adds or fixes. Show it in one call, which checks out the base in a throwaway worktree, copies in only your new test files, runs the command there, and removes the checkout however it ends:

```sh
S=$POLARIS_SKILL_DIR/scripts
"$S/at-commit.sh" --copy <new test file> [--copy <another>] -- <the command, word by word>
```

Give the command as separate words, as you would type it, such as `-- go test ./reader -run TestZoom`; wrap pipes or `&&` in `sh -c '...'`. It exits as the test did, with a last line saying how and at which commit; 125 means it could not set up the run. It must fail for the reason the change addresses, not for a missing helper. A test of behaviour the base already had passes there; say so. Commit your tests with a one-line message such as `test: cover the empty search state`.

## 3. Heavier modes, only when your brief asks

- **Property-based:** state a property that holds for every input and let the project's property library generate them (Go's `testing/quick`, fast-check, SwiftCheck).
- **Fuzz:** Go's native fuzzing, `go test -run '^$' -fuzz '^FuzzParse$' -fuzztime 60s ./parse`. Commit any crasher it finds as a seed under `testdata/fuzz/`, and report it as a failure.
- **Mutation:** only with a mutation tool the project already configures. Each surviving mutant is a gap to report.

Never add a dependency for one of them; when the project has no such tool, say so.

## 4. Run the suite

Commit everything first: `polaris proof add` stamps the result with HEAD and flags a dirty tree.

```sh
S=$POLARIS_SKILL_DIR/scripts
RUNNER=$("$S/detect.sh")
```

`detect.sh` prints the first match: `xcresult` (`[proof.ios]` configured and an Xcode project present), `gotest` (`go.mod`), `junit` (`package.json` depends on vitest or jest-junit), or `none`. The runners write `tests.json` (the meta) and `tests.md` (the table) to `<state_dir>/test-proof/$POLARIS_ORDER_ID/`, with their raw tool output in `raw/` there. Failing tests are results, not script errors: a runner exits non-zero only when it could not produce results.

- **gotest:** `"$S/gotest.sh"` runs `go test -json -coverprofile ./...`. Pass different packages or flags after `--` only if the project documents them. Run it as a job when the suite is long.
- **junit:** `"$S/junit.sh"` runs vitest (`--reporter=junit`) or jest (`jest-junit`) through the project's package manager. If the project runs its tests some other way, run them with a JUnit reporter and pass `--report <junit.xml>`.
- **xcresult:** tests run on a simulator you lease through the pilot skill's `sim.sh`, with derived data of your own. Lease it first, as one Bash call with `timeout: 600000`; exit 3 means still queued, so run the same call again until it prints a UDID. Then run the suite as a job, and release the simulator when it ends:

  ```sh
  P=$(dirname "$POLARIS_SKILL_DIR")/pilot/scripts
  "$P/sim.sh" up
  polaris job run --name tests -- "$S/xcresult.sh"
  polaris job wait tests
  "$P/sim.sh" down
  ```

  `xcresult.sh` runs `xcodebuild test -enableCodeCoverage YES -parallel-testing-enabled NO` (parallel testing would clone simulators past Polaris's cap). Never test on the golden simulator.
- **none:** `"$S/none.sh"` records that no test runner was detected.

**When a runner exits non-zero:** a missing tool or an unreadable config is an environment problem: report it with `--blocked`. A build break is not a runner error: `gotest` and `xcresult` list it as a failure.

## 5. Check and register

Read `tests.md`. Failures come first, with their location and the first line of their message; full messages are in `tests.json`. Check the totals are plausible for the project: a suite that normally has hundreds of tests reporting 3 means the wrong packages ran.

`"$S/register.sh"` runs `polaris proof add tests.md --kind tests --title "Tests: <n> passed, <m> failed" --meta-json tests.json`, placing the run in the PR body's tests table as the unit suite's "Full suite" row. For a UI test scheme or plan, run `"$S/register.sh" --group ui --name '`<test class or plan>`'` instead. Check it with `polaris proof list`.

**Register every run through `register.sh`**, never with a bare `polaris proof add --kind tests`: Polaris refuses tests proof without its passed and failed counts, which the PR's tests table shows.

**Register only the test results.** Other tool output your brief asks for, such as lint or comment-check listings and their counts, goes in your report, never in a proof note: proof notes go into the PR description, which GitHub caps.

**The order's verification command.** Run `V="$(dirname "$POLARIS_BRIEF")/../../verify.sh"` too, exactly as it is, as a job (`polaris job run --name verify -- "$V"`). It leases its own simulator when it needs one; `polaris sim release` gives it back. The driver compares its total line with the order's last accepted total, so a test lost on the way shows.

## 6. Report

Write your report to `R="$(dirname "$POLARIS_BRIEF")/report.md"`, never inside your worktree:

- `verify.sh`'s total line, and why it differs from the runner's totals when it does (another scheme, test plan or package set)

- each test you added: the behaviour it pins, and the command and output showing it fail at the base (or why it passes there)
- any behaviour left without a test, and the check you ran instead
- the runner, the totals, and each failure with its location

Register it with `polaris agent report --summary "$R"`.
