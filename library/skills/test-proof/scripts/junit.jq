# junit.jq: turn the values junit.sh read from a JUnit XML file into the
# tests Meta JSON.
#
# Run with -n. Arguments:
#   $totals    (--argjson) {tests, failed, skipped, time} from the XML
#   $cases     (--slurpfile) one {classname, name, file, line, message, body}
#              per failed or errored testcase, in document order
#   $coverage  (--slurpfile) an istanbul coverage-summary.json, or empty
#   $roots     (--argjson) worktree paths to strip from failure locations
#
# Vitest puts the test file in classname; jest-junit may set a file
# attribute. The line comes from the line attribute, or from the first
# "<file>:<line>" in the failure body.

include "common";

def source_path: test("\\.(c|m)?(j|t)sx?$|\\.(py|rb|go|java|kt|swift|cs|php|rs)$");

def strip_ansi: gsub("\u001b\\[[0-9;]*m"; "");

($cases | map(
    . as $c
    | (if ($c.file // "") != "" then $c.file
       elif ($c.classname // "") | source_path then $c.classname
       else null end) as $file
    | (if ($c.line // "") | test("^[0-9]+$") then ($c.line | tonumber)
       elif $file then
         (($file | split("/") | last) as $base
          | first(($c.body // "") | strip_ansi | scan("[^\\s(]*" + ($base | gsub("\\."; "\\.")) + ":([0-9]+)") | .[0] | tonumber) // null)
       else null end) as $line
    | {
        name: (if ($c.classname // "") == "" or $c.classname == $file or ($c.name | startswith($c.classname))
               then $c.name else $c.classname + " > " + $c.name end),
        message: ((if ($c.message // "") != "" then $c.message else ($c.body // "") end)
                  | strip_ansi | split("\n") | trim_lines | join("\n")
                  | if . == "" then "failed with no message" else . end | cap),
        file: (if $file then $file | relpath($roots) else null end),
        line: $line
      })) as $failures
| ($coverage[0].total.lines.pct // null) as $cov
| {
    runner: "junit",
    passed: ([$totals.tests - $totals.failed - $totals.skipped, 0] | max),
    failed: $totals.failed,
    skipped: $totals.skipped,
    duration_s: ($totals.time | round2),
    coverage_pct: (if ($cov | type) == "number" then $cov | round2 else null end),
    failures: $failures
  }
| meta
