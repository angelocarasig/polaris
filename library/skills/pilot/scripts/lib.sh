# shellcheck shell=bash disable=SC2034 # load_config sets globals for the sourcing scripts.
# Shared helpers for the pilot scripts. Source it; do not run it.
# Written for the macOS system bash (3.2): no associative arrays or mapfile.

set -euo pipefail

POLARIS_BIN=${POLARIS_BIN:-polaris}
AXE=${AXE:-axe}
# Seconds to wait for a booted simulator to accept AXe connections.
PILOT_READY_TIMEOUT=${PILOT_READY_TIMEOUT:-60}

die() {
	echo "pilot: $*" >&2
	exit 1
}

log() {
	echo "pilot: $*" >&2
}

need() {
	local tool
	for tool in "$@"; do
		command -v "$tool" >/dev/null 2>&1 || die "$tool not found on PATH"
	done
}

# check_order validates POLARIS_ORDER_ID and sets ORDER, and sets HOLDER to
# the session that holds the simulator lease, as `polaris sim acquire`
# picks it: POLARIS_AGENT_ID, else POLARIS_TASK_KEY. Each holder of an
# order (a pilot and a tester, say) keeps its own lease, udid file and build
# output. The whitelist keeps every path a single plain name.
check_order() {
	ORDER=${POLARIS_ORDER_ID:-}
	[ -n "$ORDER" ] || die "POLARIS_ORDER_ID is not set: run inside a Polaris session"
	HOLDER=${POLARIS_AGENT_ID:-${POLARIS_TASK_KEY:-}}
	[ -n "$HOLDER" ] || die "neither POLARIS_AGENT_ID nor POLARIS_TASK_KEY is set: run inside an agent or stage session"
	local name
	for name in "$ORDER" "$HOLDER"; do
		case "$name" in
		*[!A-Za-z0-9._-]* | .* | -*) die "\"$name\" is not a safe path name" ;;
		esac
	done
}

# signing_args sets SIGNING_ARGS to the xcodebuild settings for [proof.ios]
# signing $1. adhoc signs the simulator build with "-", so entitlements such
# as App Groups are embedded; an unsigned app that needs them crashes on
# launch. none turns signing off. test/scripts/lib.sh has the same
# function: keep them in step.
signing_args() {
	case "$1" in
	adhoc) SIGNING_ARGS=(CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= PROVISIONING_PROFILE_SPECIFIER=) ;;
	none) SIGNING_ARGS=(CODE_SIGNING_ALLOWED=NO) ;;
	*)
		log "[proof.ios] signing \"$1\" is not adhoc or none"
		return 1
		;;
	esac
}

# read_config reads `polaris proof config --json` and sets STATE_DIR,
# FLOWS_DIR, WORKTREE, WORK, DERIVED, SIGNING_ARGS and the IOS_* settings.
# It returns 1 instead of exiting, so sim.sh down can still clean up when it fails.
read_config() {
	local json tool
	for tool in jq "$POLARIS_BIN"; do
		command -v "$tool" >/dev/null 2>&1 || {
			log "$tool not found on PATH"
			return 1
		}
	done
	json=$("$POLARIS_BIN" proof config --json) || {
		log "polaris proof config --json failed"
		return 1
	}
	STATE_DIR=$(jq -r '.state_dir' <<<"$json") || return 1
	case "$STATE_DIR" in
	/*) ;;
	*)
		log "state_dir \"$STATE_DIR\" is not an absolute path"
		return 1
		;;
	esac
	FLOWS_DIR=$(jq -r '.flows_dir' <<<"$json") || return 1
	WORK="$STATE_DIR/pilot/$ORDER/$HOLDER"
	DERIVED="$STATE_DIR/derived/$ORDER/$HOLDER"
	if [ "$(jq -r '.ios != null' <<<"$json")" != true ]; then
		log "[proof.ios] is missing or invalid in .polaris/config.toml; see the 'config warning: proof.ios' line above, or run: polaris proof config"
		return 1
	fi
	IOS_WORKSPACE=$(jq -r '.ios.workspace' <<<"$json")
	IOS_PROJECT=$(jq -r '.ios.project' <<<"$json")
	IOS_SCHEME=$(jq -r '.ios.scheme' <<<"$json")
	IOS_BUNDLE_ID=$(jq -r '.ios.bundle_id' <<<"$json")
	IOS_GOLDEN=$(jq -r '.ios.golden_simulator' <<<"$json")
	IOS_SIGNING=$(jq -r '.ios.signing' <<<"$json")
	signing_args "$IOS_SIGNING" || return 1
	WORKTREE=${POLARIS_WORKTREE:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}
}

# load_config validates the order and reads the config, exiting on failure.
load_config() {
	check_order
	read_config || exit 1
	mkdir -p "$WORK"
}

# current_udid prints the leased simulator's UDID, recorded by `sim.sh up`.
current_udid() {
	[ -s "$WORK/udid" ] || die "no simulator for $HOLDER of order $ORDER: run sim.sh up first"
	cat "$WORK/udid"
}

# wait_axe_ready is the readiness gate. simctl bootstatus returning does not
# mean AXe can connect, and reading accessibility before the displays are up
# can break AXe until the simulator reboots. So poll `axe displays` first,
# then `axe describe-ui`, every 2s, and fail after the timeout.
wait_axe_ready() {
	local udid=$1 step=displays deadline=$((SECONDS + PILOT_READY_TIMEOUT))
	while :; do
		if [ "$step" = displays ] && "$AXE" displays --udid "$udid" >/dev/null 2>&1; then
			step=describe-ui
		fi
		if [ "$step" = describe-ui ] && "$AXE" describe-ui --minimal-keys --udid "$udid" >/dev/null 2>&1; then
			log "simulator $udid is AXe-ready"
			return 0
		fi
		if [ "$SECONDS" -ge "$deadline" ]; then
			die "simulator not AXe-ready: axe $step --udid $udid still failing after ${PILOT_READY_TIMEOUT}s. Fail the stage; do not retry in a loop."
		fi
		sleep 2
	done
}
