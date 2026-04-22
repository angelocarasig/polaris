# Shared jq definitions for the test-proof scripts: jq -L <scripts> 'include "common"; ...'

# round2 rounds a number to 2 decimal places.
def round2: (. * 100 | round) / 100;

# pct is covered/total as a percentage, or null when nothing was measured.
def pct($covered; $total):
  if ($total // 0) > 0 then ($covered / $total * 100 | round2) else null end;

# relpath strips the first root in $roots that prefixes the path, so
# failure locations read relative to the worktree.
def relpath($roots):
  . as $p
  | first($roots[] as $r | select($r != "" and ($p | startswith($r + "/"))) | $p[($r | length) + 1:]) // $p;

# cap keeps failure messages small enough for the PR body.
def cap:
  if length > 4000 then .[0:4000] + "\n... (truncated)" else . end;

# trim_lines drops leading and trailing blank lines from an array of lines.
def trim_lines:
  until(length == 0 or (.[0] | test("\\S")); .[1:])
  | until(length == 0 or (.[-1] | test("\\S")); .[:-1]);

# dedent removes the indentation shared by every non-blank line.
def dedent:
  . as $ls
  | ([$ls[] | select(test("\\S")) | (match("^[ \\t]*").length)] | min // 0) as $n
  | $ls | map(.[$n:]);

# meta orders the tests Meta keys (schema from phase 28) and keeps the
# optional coverage_delta_pct and note only when they are set.
def meta:
  {runner, passed, failed, skipped, duration_s, coverage_pct}
  + (if .coverage_delta_pct != null then {coverage_delta_pct} else {} end)
  + {failures}
  + (if .note then {note} else {} end);
