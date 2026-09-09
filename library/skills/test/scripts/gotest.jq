# gotest.jq: turn `go test -json` output into the tests Meta JSON.
#
# Run with -n -R so non-JSON lines are skipped. Arguments:
#   $packages  `go list -e -json=ImportPath,Dir ./...` output (--slurpfile),
#              to place t.Error locations, printed as a bare file name, in
#              their package directory
#   $cover     {covered, total} statements from the coverprofile, or null
#   $roots     worktree paths to strip from absolute locations
#
# Counting: subtests are tests, so passed and skipped count leaf tests only.
# A failed test is listed unless one of its subtests failed too, so a
# failing subtest is not reported twice. A package that failed without a
# failing test (a build failure, a panic in TestMain) is listed by its
# import path.

include "common";

def parents($names):
  reduce $names[] as $n ({};
    ($n | split("/")) as $parts
    | reduce range(1; $parts | length) as $i (.; .[$parts[:$i] | join("/")] = true));

def location_line:
  capture("^(?<file>[^\\s:]+\\.go):(?<line>[0-9]+)(:[0-9]+)?: ");

# locate turns output lines into {file, line, message}. file is relative to
# the package directory when Go printed a bare file name.
def locate($pkgdir):
  (map(select(test("\\S"))) | first // "") as $first
  | (first($first | location_line) // null) as $loc
  | if $loc then
      {
        file: (if ($loc.file | contains("/")) or $pkgdir == null or $pkgdir == ""
               then $loc.file else $pkgdir + "/" + $loc.file end),
        line: ($loc.line | tonumber),
        message: (map(if . == $first then sub("^[^\\s:]+\\.go:[0-9]+(:[0-9]+)?: "; "") else . end) | join("\n"))
      }
    else
      # A panic trace: the first frame inside the worktree.
      (first(.[] | capture("(?<file>/\\S+\\.go):(?<line>[0-9]+)")
        | select(.file as $f | any($roots[]; . as $r | $r != "" and ($f | startswith($r + "/")))))
       // null) as $abs
      | {
          file: ($abs.file // null),
          line: (if $abs then ($abs.line | tonumber) else null end),
          message: join("\n")
        }
    end;

def frame_line:
  test("^\\s*(=== (RUN|PAUSE|CONT|NAME)|--- (FAIL|PASS|SKIP|BENCH))");

def clean: split("\n") | map(select(frame_line | not)) | dedent | trim_lines;

def epoch:
  capture("^(?<base>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?<frac>\\.[0-9]+)?(?<tz>Z|[+-][0-9]{2}:[0-9]{2})$")
  | ((.base + "Z") | fromdateiso8601)
    + (("0" + (.frac // "")) | tonumber)
    - (if .tz == "Z" then 0
       else ((.tz[1:3] | tonumber) * 3600 + (.tz[4:6] | tonumber) * 60) * (if .tz[0:1] == "-" then -1 else 1 end)
       end);

[inputs | fromjson? | select(type == "object")] as $events
| ($packages | map(select(.ImportPath and .Dir) | {key: .ImportPath, value: (.Dir | relpath($roots))})
   | map(.value as $v | if any($roots[]; . == $v) then .value = "" else . end) | from_entries) as $dirs
| ($events | map(select(.Test != null and (.Action == "pass" or .Action == "fail" or .Action == "skip")))
   | group_by([.Package, .Test]) | map(last)) as $tests
| ($tests | group_by(.Package) | map({key: .[0].Package, value: parents(map(.Test))}) | from_entries) as $parent
| ($tests | map(select(.Action == "fail")) | group_by(.Package)
   | map({key: .[0].Package, value: parents(map(.Test))}) | from_entries) as $failedParent
| (reduce ($events[] | select(.Action == "output" and .Test != null)) as $e ({};
    .[$e.Package + " " + $e.Test] += $e.Output)) as $out
| ($tests | map(select(($parent[.Package][.Test] // false) | not))) as $leaves
| ($tests
   | map(select(.Action == "fail" and (($failedParent[.Package][.Test] // false) | not)))
   | map(. as $t
       | ($out[$t.Package + " " + $t.Test] // "" | clean) as $lines
       | ($lines | locate($dirs[$t.Package]))
       | {
           name: ($t.Package + "." + $t.Test),
           message: (if .message == "" then "failed with no output" else .message end | cap),
           file: (.file | if . then relpath($roots) else . end),
           line
         })) as $testFailures
| ($events | map(select(.Action == "fail" and .Test == null)) | group_by(.Package) | map(last)
   | map(select(. as $p | $testFailures | any(.name | startswith($p.Package + ".")) | not))
   | map(. as $p
       | (if $p.FailedBuild then
            [$events[] | select(.Action == "build-output" and .ImportPath == $p.FailedBuild) | .Output]
            | join("") | split("\n") | map(select(startswith("# ") | not)) | trim_lines
          else
            [$events[] | select(.Action == "output" and .Package == $p.Package and .Test == null) | .Output]
            | join("") | split("\n")
            | map(select(test("^(FAIL|ok |PASS$|coverage: |\\s*$)") | not)) | trim_lines
          end) as $lines
       | ($lines | locate(null))
       | {
           name: $p.Package,
           message: (if .message == "" then (if $p.FailedBuild then "build failed" else "package failed with no failing test" end) else .message end | cap),
           file: (.file | if . then relpath($roots) else . end),
           line
         })) as $pkgFailures
| ([$events[] | .Time | strings | epoch?]) as $times
| {
    runner: "gotest",
    passed: ($leaves | map(select(.Action == "pass")) | length),
    failed: (($testFailures + $pkgFailures) | length),
    skipped: ($leaves | map(select(.Action == "skip")) | length),
    duration_s: (if ($times | length) > 0 then ($times | max - min) | round2
                 else [$events[] | select(.Test == null and (.Action == "pass" or .Action == "fail")) | .Elapsed // 0] | add // 0 | round2 end),
    coverage_pct: (if $cover then pct($cover.covered; $cover.total) else null end),
    failures: (($testFailures + $pkgFailures) | sort_by(.name))
  }
| meta
