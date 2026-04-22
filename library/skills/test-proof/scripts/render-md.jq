# render-md.jq: render the tests Meta JSON as tests.md, failures first.
# Run with -r on tests.json.

def cell: tostring | gsub("\r?\n"; " ") | gsub("\\|"; "\\|");
def code: "`" + (tostring | gsub("`"; "'")) + "`";
def short: if length > 200 then .[0:197] + "..." else . end;
def first_line: split("\n") | map(select(test("\\S"))) | first // "";
def location:
  if .file == null then "-"
  elif .line == null then (.file | code)
  else ("\(.file):\(.line)" | code) end;
def runner_label:
  {xcresult: "xcodebuild test", gotest: "go test", junit: "JUnit", none: "no runner"}[.] // .;
def pct_label: if . == null then "n/a" else "\(.)%" end;
def delta_label: if . == null then "n/a" elif . > 0 then "+\(.)" else "\(.)" end;

[
  "## Tests (\(.runner | runner_label))",
  "",
  (if .note then "_\(.note)_"
   elif .failed > 0 then "**FAILED:** \(.failed) failed, \(.passed) passed, \(.skipped) skipped."
   else "**PASSED:** \(.passed) passed, \(.skipped) skipped." end),
  "",
  (if (.failures | length) > 0 then
     "### Failures",
     "",
     "| Test | Location | Message |",
     "|---|---|---|",
     (.failures[] | "| \(.name | cell | code) | \(location) | \(.message | first_line | short | cell) |"),
     ""
   else empty end),
  (if .note then empty else
     "### Summary",
     "",
     "| Passed | Failed | Skipped | Duration | Coverage | Coverage change |",
     "|---:|---:|---:|---:|---:|---:|",
     "| \(.passed) | \(.failed) | \(.skipped) | \(.duration_s) s | \(.coverage_pct | pct_label) | \(.coverage_delta_pct | delta_label) |",
     ""
   end)
] | join("\n")
