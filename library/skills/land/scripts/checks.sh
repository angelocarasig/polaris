#!/usr/bin/env bash
# checks.sh [-- <runner args>]: run the project's tests on HEAD with the
# runner test-proof picks (its detect.sh and runner scripts), and keep the
# result as <state_dir>/land/<order>/tests.json, stamped with HEAD in
# tests.sha, for merge.sh's baseline. Prints the runner and the totals.
# Exits 0 when no test failed, 1 when some did or no results were produced.
# Arguments after -- go to the runner script (e.g. -- -- -tags integration ./...).

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

if [ $# -gt 0 ]; then
	[ "$1" = -- ] || die "usage: checks.sh [-- <runner args>]"
	shift
fi
load_config
require_clean

[ -n "${POLARIS_SKILL_DIR:-}" ] || die "POLARIS_SKILL_DIR is not set: run inside a Polaris session"
TP=$(dirname "$POLARIS_SKILL_DIR")/test-proof/scripts
[ -x "$TP/detect.sh" ] || die "the test-proof skill is not installed next to land ($TP)"

rm -f "$WORK/tests.json" "$WORK/tests.sha"
head=$(git_wt rev-parse HEAD)
runner=$("$TP/detect.sh")
log "running $runner on $head"
if [ "$runner" = xcresult ]; then
	V=$(dirname "$POLARIS_SKILL_DIR")/verify-ios/scripts
	[ -x "$V/sim.sh" ] || die "xcresult needs the verify-ios skill's sim.sh ($V)"
	trap '"$V/sim.sh" down' EXIT
	"$V/sim.sh" up
fi
out=$("$TP/$runner.sh" "$@") || die "$runner.sh produced no results"
[ -s "$out/tests.json" ] || die "$runner.sh wrote no tests.json in $out"

cp "$out/tests.json" "$WORK/tests.json"
printf '%s\n' "$head" >"$WORK/tests.sha"
jq -r --arg r "$runner" '"\($r): \(.passed) passed, \(.failed) failed, \(.skipped) skipped"' "$WORK/tests.json"
failed=$(jq -r '.failed' "$WORK/tests.json")
if [ "$failed" != 0 ]; then
	jq -r '.failures[]? | "FAIL \(.name)\(if .file then " (\(.file)\(if .line then ":\(.line)" else "" end))" else "" end): \((.message // "") | split("\n")[0])"' "$WORK/tests.json"
	exit 1
fi
