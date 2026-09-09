# xcresult.jq: turn xcresulttool and xccov JSON into the tests Meta JSON.
#
# Run with -n. Arguments (each --slurpfile, empty when the file is missing):
#   $summary   xcresulttool get test-results summary --compact
#   $tests     xcresulttool get test-results tests --compact
#   $coverage  xccov view --report --json
#   $build_error (--rawfile) compiler errors when the build failed before any
#              test ran, else empty
#   $scheme    (--arg) the scheme, named in a build failure
#   $roots     (--argjson) worktree paths to strip from failure locations
#
# Totals come from the summary; expected failures count as passed. Failures
# come from the test tree, which has source locations, and fall back to the
# summary's testFailures. A build failure is listed as one failure, located
# at its first compiler error. Coverage leaves out test bundles (.xctest).

include "common";

def build_failure:
  split("\n") | map(select(test("\\S"))) as $lines
  | (first($lines[] | capture("^(?<file>/[^:]+):(?<line>[0-9]+):([0-9]+:)? (fatal )?error: ")) // null) as $loc
  | {
      name: "\($scheme) (build)",
      message: ($lines | join("\n") | cap),
      file: (if $loc then $loc.file | relpath($roots) else null end),
      line: (if $loc then $loc.line | tonumber else null end)
    };

($summary[0] // {}) as $s
| ([($tests[0].testNodes // [])[] | .. | objects | select(.nodeType == "Test Case" and .result == "Failed")]
   | map(. as $case
       | [$case | .. | objects | select(.nodeType == "Failure Message")] as $msgs
       | (first($msgs[] | .sourceLocation | objects) // null) as $loc
       | {
           name: ($case.nodeIdentifier // $case.name),
           message: (($msgs | map(.name) | join("\n")) | if . == "" then "failed with no message" else . end | cap),
           file: (if $loc then $loc.filePath | relpath($roots) else null end),
           line: (if $loc then $loc.lineNumber else null end)
         })) as $treeFailures
| (if ($treeFailures | length) > 0 then $treeFailures
   else ($s.testFailures // []) | map({
       name: (.testIdentifierString // .testName),
       message: ((.failureText // "failed with no message") | cap),
       file: null,
       line: null
     })
   end
   + (if ($build_error | test("\\S")) then [$build_error | build_failure] else [] end)) as $failures
| ([($coverage[0].targets // [])[]
    | select(((.buildProductPath // "") | test("\\.xctest(/|$)")) | not)]) as $targets
| {
    runner: "xcresult",
    passed: (($s.passedTests // 0) + ($s.expectedFailures // 0)),
    failed: ([($s.failedTests // 0), ($failures | length)] | max),
    skipped: ($s.skippedTests // 0),
    duration_s: (if ($s.finishTime | type) == "number" and ($s.startTime | type) == "number"
                 then ($s.finishTime - $s.startTime) | round2 else 0 end),
    coverage_pct: pct($targets | map(.coveredLines // 0) | add // 0; $targets | map(.executableLines // 0) | add // 0),
    failures: $failures
  }
| meta
