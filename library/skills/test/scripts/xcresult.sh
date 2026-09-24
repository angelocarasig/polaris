#!/usr/bin/env bash
# xcresult.sh [--from-json <dir>] [--base <sha>] [--destination <spec>]
#
# Runs the [proof.ios] scheme's tests with coverage into
# <state_dir>/derived/<order>/<holder>/tests.xcresult, records xcresulttool and xccov
# JSON in the order's raw/ folder, and writes tests.json and tests.md (see
# lib.sh finish). Failing tests are results, not errors: it exits 0 whenever
# the result bundle has test results.
#
#   --from-json <dir>     parse recorded outputs instead: summary.json, and
#                         optionally tests.json and coverage.json
#   --base <sha>          the commit to compare coverage with
#   --destination <spec>  xcodebuild -destination (default: id=<UDID> of the
#                         simulator this session leased with the pilot
#                         skill's `sim.sh up`)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

# refuse_golden_destination dies if the destination names the golden
# simulator, by name or by UDID. Tests must run on the order's clone.
refuse_golden_destination() {
	local spec=$1 golden_udids udid
	case ",$spec," in
	*",name=$IOS_GOLDEN,"*) die "--destination names the golden simulator $IOS_GOLDEN: use the order's clone" ;;
	esac
	golden_udids=$(xcrun simctl list devices --json |
		jq -r --arg n "$IOS_GOLDEN" '.devices[][] | select(.name == $n) | .udid')
	for udid in $golden_udids; do
		case ",$spec," in
		*",id=$udid,"*) die "--destination is the golden simulator $IOS_GOLDEN ($udid): use the order's clone" ;;
		esac
	done
}

usage="usage: xcresult.sh [--from-json <dir>] [--base <sha>] [--destination <spec>]"
from=""
base=""
destination=""
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "$usage"
	case "$1" in
	--from-json) from=$(from_json_dir "$2") ;;
	--base) base=$2 ;;
	--destination) destination=$2 ;;
	*) die "$usage" ;;
	esac
	shift 2
done
load_config

if [ -z "$from" ]; then
	[ "$HAS_IOS" = true ] || die "[proof.ios] is missing or invalid in .polaris/config.toml; run: polaris proof config"
	need xcodebuild xcrun
	[ -n "$HOLDER" ] || die "neither POLARIS_AGENT_ID nor POLARIS_TASK_KEY is set: run inside an agent or stage session"
	if [ -z "$destination" ]; then
		udid_file="$SIM_WORK/udid"
		[ -s "$udid_file" ] ||
			die "no simulator for $HOLDER of order $ORDER: run the pilot skill's sim.sh up first, or pass --destination"
		destination="id=$(cat "$udid_file")"
	fi
	refuse_golden_destination "$destination"
	if [ -n "$IOS_WORKSPACE" ]; then
		source_args=(-workspace "$WORKTREE/$IOS_WORKSPACE")
	else
		source_args=(-project "$WORKTREE/$IOS_PROJECT")
	fi
	bundle="$DERIVED/tests.xcresult"
	rm -rf "$RAW" "$bundle"
	mkdir -p "$RAW" "$DERIVED"
	log "testing scheme $IOS_SCHEME on $destination (log: $RAW/xcodebuild.log)"
	rc=0
	# Parallel testing clones the destination for each worker; tests run
	# only on the leased simulator, so Polaris's simulator cap holds.
	xcodebuild test "${source_args[@]}" -scheme "$IOS_SCHEME" -destination "$destination" \
		-parallel-testing-enabled NO \
		-derivedDataPath "$DERIVED" -resultBundlePath "$bundle" -enableCodeCoverage YES \
		"${SIGNING_ARGS[@]}" >"$RAW/xcodebuild.log" 2>&1 || rc=$?
	if ! xcrun xcresulttool get test-results summary --path "$bundle" --compact \
		>"$RAW/summary.json" 2>"$RAW/xcresulttool.err"; then
		tail -n 40 "$RAW/xcodebuild.log" >&2
		die "xcodebuild test (exit $rc) left no test results; full log: $RAW/xcodebuild.log"
	fi
	xcrun xcresulttool get test-results tests --path "$bundle" --compact \
		>"$RAW/tests.json" 2>>"$RAW/xcresulttool.err" || rm -f "$RAW/tests.json"
	# No coverage data (e.g. coverage disabled in the scheme) is not an error.
	xcrun xccov view --report --json "$bundle" >"$RAW/coverage.json" 2>/dev/null || rm -f "$RAW/coverage.json"
	# A failed build still leaves a bundle, with no tests in it. Keep the
	# compiler errors so the build break is listed as a failure.
	if [ "$rc" -ne 0 ] && [ "$(jq -r '.totalTestCount // 0' "$RAW/summary.json")" = 0 ]; then
		grep -E '^(/[^:]+:[0-9]+:([0-9]+:)? )?(fatal )?error: ' "$RAW/xcodebuild.log" |
			awk '!seen[$0]++' | head -n 20 >"$RAW/build-error.txt" || true
		[ -s "$RAW/build-error.txt" ] || tail -n 20 "$RAW/xcodebuild.log" >"$RAW/build-error.txt"
	fi
	from=$RAW
fi

[ -f "$from/summary.json" ] || die "$from/summary.json not found"
tests=$from/tests.json
[ -f "$tests" ] || tests=/dev/null
coverage=$from/coverage.json
[ -f "$coverage" ] || coverage=/dev/null
build_error=$from/build-error.txt
[ -f "$build_error" ] || build_error=/dev/null

jq -n -L "$SCRIPTS" --slurpfile summary "$from/summary.json" --slurpfile tests "$tests" \
	--slurpfile coverage "$coverage" --rawfile build_error "$build_error" \
	--arg scheme "${IOS_SCHEME:-xcodebuild}" --argjson roots "$(roots_json)" \
	-f "$SCRIPTS/xcresult.jq" |
	finish "$base"
