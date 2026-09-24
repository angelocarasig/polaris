# shellcheck shell=bash disable=SC2034 # load_config sets globals for the sourcing scripts.
# Shared helpers for the test-proof scripts. Source it; do not run it.
# Written for the macOS system bash (3.2): no associative arrays or mapfile.
# Follows pilot/scripts/lib.sh; skills are linked one by one, so a
# skill cannot rely on another skill's files being installed next to it.

set -euo pipefail

POLARIS_BIN=${POLARIS_BIN:-polaris}
SCRIPTS=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

die() {
	echo "test-proof: $*" >&2
	exit 1
}

log() {
	echo "test-proof: $*" >&2
}

need() {
	local tool
	for tool in "$@"; do
		command -v "$tool" >/dev/null 2>&1 || die "$tool not found on PATH"
	done
}

# signing_args sets SIGNING_ARGS to the xcodebuild settings for [proof.ios]
# signing $1. adhoc signs the simulator build with "-", so entitlements such
# as App Groups are embedded; an unsigned test host that needs them crashes
# before XCTest connects. none turns signing off. pilot/scripts/lib.sh
# has the same function: keep them in step.
signing_args() {
	case "$1" in
	adhoc) SIGNING_ARGS=(CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= PROVISIONING_PROFILE_SPECIFIER=) ;;
	none) SIGNING_ARGS=(CODE_SIGNING_ALLOWED=NO) ;;
	*) die "[proof.ios] signing \"$1\" is not adhoc or none" ;;
	esac
}

# load_config reads `polaris proof config --json` and sets ORDER, HOLDER,
# STATE_DIR, BASELINE_DIR, HAS_IOS, the IOS_* settings, SIGNING_ARGS,
# WORKTREE, WORK (this order's outputs), RAW (recorded tool outputs),
# SIM_WORK (the pilot skill's sim.sh folder for this holder: its lease and
# udid) and DERIVED (xcodebuild's folder for this holder, which sim.sh down
# removes). HOLDER is POLARIS_AGENT_ID, else POLARIS_TASK_KEY, as in the
# pilot skill's lib.sh: keep them in step.
load_config() {
	local json dir name
	need jq "$POLARIS_BIN"
	ORDER=${POLARIS_ORDER_ID:-}
	[ -n "$ORDER" ] || die "POLARIS_ORDER_ID is not set: run inside a Polaris session"
	HOLDER=${POLARIS_AGENT_ID:-${POLARIS_TASK_KEY:-}}
	for name in "$ORDER" "$HOLDER"; do
		case "$name" in
		*[!A-Za-z0-9._-]* | .* | -*) die "\"$name\" is not a safe directory name" ;;
		esac
	done
	json=$("$POLARIS_BIN" proof config --json) || die "polaris proof config --json failed"
	STATE_DIR=$(jq -r '.state_dir' <<<"$json")
	BASELINE_DIR=$(jq -r '.baseline_dir' <<<"$json")
	for dir in "$STATE_DIR" "$BASELINE_DIR"; do
		case "$dir" in
		/*) ;;
		*) die "polaris proof config: \"$dir\" is not an absolute path" ;;
		esac
	done
	HAS_IOS=$(jq -r '.ios != null' <<<"$json")
	IOS_WORKSPACE=$(jq -r '.ios.workspace // ""' <<<"$json")
	IOS_PROJECT=$(jq -r '.ios.project // ""' <<<"$json")
	IOS_SCHEME=$(jq -r '.ios.scheme // ""' <<<"$json")
	IOS_GOLDEN=$(jq -r '.ios.golden_simulator // "Golden"' <<<"$json")
	IOS_SIGNING=$(jq -r '.ios.signing // "adhoc"' <<<"$json")
	signing_args "$IOS_SIGNING"
	WORKTREE=${POLARIS_WORKTREE:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}
	WORK="$STATE_DIR/test-proof/$ORDER"
	RAW="$WORK/raw"
	SIM_WORK="$STATE_DIR/pilot/$ORDER/$HOLDER"
	DERIVED="$STATE_DIR/derived/$ORDER/$HOLDER"
	mkdir -p "$WORK"
}

# roots_json prints the worktree path, and its resolved form when it differs
# (/tmp vs /private/tmp), as a JSON array for stripping absolute locations.
roots_json() {
	local real
	real=$(cd "$WORKTREE" 2>/dev/null && pwd -P) || real=$WORKTREE
	jq -cn --arg a "$WORKTREE" --arg b "$real" '[$a, $b] | unique'
}

# base_sha prints the commit the order branched from: $1 when given, else
# the merge base of HEAD and origin's default branch (or main). Prints
# nothing when it cannot tell, which leaves the coverage delta out.
base_sha() {
	local ref
	if [ -n "${1:-}" ]; then
		echo "$1"
		return
	fi
	ref=$(git -C "$WORKTREE" symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null) || ref=main
	git -C "$WORKTREE" merge-base HEAD "$ref" 2>/dev/null || true
}

# finish takes a runner's result JSON on stdin, adds coverage_delta_pct when
# <baseline_dir>/<base>.json exists ($1 is --base, possibly empty), and
# writes $WORK/tests.json and $WORK/tests.md. It prints the work dir.
finish() {
	local base baseline=/dev/null result
	result=$(cat)
	base=$(base_sha "${1:-}")
	case "$base" in
	"") ;;
	*[!0-9a-f]*) log "ignoring base \"$base\": not a commit SHA" ;;
	*)
		if [ -f "$BASELINE_DIR/$base.json" ]; then
			baseline="$BASELINE_DIR/$base.json"
			log "coverage baseline: $baseline"
		fi
		;;
	esac
	jq -L "$SCRIPTS" --slurpfile baseline "$baseline" '
		include "common";
		($baseline[0].coverage_pct // null) as $old
		| if (.coverage_pct | type) == "number" and ($old | type) == "number"
		  then .coverage_delta_pct = ((.coverage_pct - $old) | round2) else . end
		| meta
	' <<<"$result" >"$WORK/tests.json"
	jq -r -f "$SCRIPTS/render-md.jq" "$WORK/tests.json" >"$WORK/tests.md"
	log "$(jq -r '"\(.passed) passed, \(.failed) failed, \(.skipped) skipped"' "$WORK/tests.json"); wrote $WORK/tests.json and tests.md"
	echo "$WORK"
}

# from_json_dir validates a --from-json directory and prints its absolute path.
from_json_dir() {
	[ -d "${1:-}" ] || die "--from-json needs a directory of recorded tool outputs"
	(cd "$1" && pwd)
}
