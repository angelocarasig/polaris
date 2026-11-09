#!/usr/bin/env bash
# sim.sh up|ready|down: manage the simulator this session leases from Polaris.
#
#   up     lease a clone of [proof.ios] golden_simulator (`polaris sim
#          acquire --wait`, which queues behind other orders when every
#          simulator is taken), boot it, run axe doctor and the readiness
#          gate, and print the UDID. Exits 3 while still queued: run it
#          again, and the queue keeps this session's place. With
#          SIM_EXCLUSIVE=1 the lease is exclusive (`--exclusive`): granted
#          once no other simulator is leased, and none is granted while
#          it is held, for measuring
#   ready  run the readiness gate again (after launching an app)
#   down   release every lease this session holds (`polaris sim release`),
#          so Polaris deletes the clone, then delete the derived build
#          output; safe to run any number of times
#
# The lease, udid and build output belong to this session's holder
# (POLARIS_AGENT_ID, else POLARIS_TASK_KEY): a pilot and a tester of one
# order each lease their own simulator. Polaris keeps the lease id; this
# script never stores it.
#
# Polaris clones and deletes simulators; this script never does. The golden
# simulator is only ever cloned, never booted, changed or deleted.
# A lease left by a crash ends when the session's stage or agent does.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

# One acquire wait, short enough that up (wait, boot and readiness gate)
# fits one 10-minute Bash call.
PILOT_ACQUIRE_TIMEOUT=${PILOT_ACQUIRE_TIMEOUT:-7m}

# sim_down releases this session's leases, then removes the holder's build
# output. It needs only check_order, so it still runs when the config cannot
# be read; WORK and DERIVED are then unset and skipped.
sim_down() {
	log "releasing this session's simulator lease"
	"$POLARIS_BIN" sim release >/dev/null ||
		log "could not release the lease; Polaris releases it when this session's stage or agent ends"
	if [ -n "${WORK:-}" ]; then
		rm -f "$WORK/udid"
	fi
	if [ -n "${DERIVED:-}" ]; then
		[ "$DERIVED" = "$STATE_DIR/derived/$ORDER/$HOLDER" ] || die "refusing to remove unexpected path $DERIVED"
		rm -rf -- "$DERIVED"
	else
		log "config unreadable; left the order's derived build output in place"
	fi
}

sim_up() {
	need "$AXE"
	mkdir -p "$WORK"

	local lease udid rc=0 exclusive=
	# A profiler measuring sets SIM_EXCLUSIVE=1 to hold the machine alone.
	[ "${SIM_EXCLUSIVE:-}" = 1 ] && exclusive=--exclusive
	lease=$("$POLARIS_BIN" sim acquire --wait --timeout "$PILOT_ACQUIRE_TIMEOUT" $exclusive) || rc=$?
	if [ "$rc" -eq 3 ]; then
		log "still queued for a simulator; run sim.sh up again, the queue keeps your place"
		exit 3
	fi
	[ "$rc" -eq 0 ] || die "could not lease a simulator (see polaris sim acquire above)"
	udid=$(jq -r '.udid' <<<"$lease")
	echo "$udid" >"$WORK/udid"
	log "leased $(jq -r '.name' <<<"$lease") ($udid)"
	# A lease held from an earlier up is already booted; bootstatus -b boots
	# it otherwise, and fails when it cannot.
	xcrun simctl boot "$udid" >/dev/null 2>&1 || true
	xcrun simctl bootstatus "$udid" -b >/dev/null || die "could not boot $udid"
	"$AXE" doctor --udid "$udid" >/dev/null || die "axe doctor failed for $udid"
	wait_axe_ready "$udid"
	echo "$udid"
}

case "${1:-}" in
up)
	load_config
	sim_up
	;;
ready)
	load_config
	wait_axe_ready "$(current_udid)"
	;;
down)
	check_order
	if ! read_config; then
		log "config unreadable or [proof.ios] missing; Polaris releases the lease when this session ends"
	fi
	sim_down
	;;
*) die "usage: sim.sh up|ready|down" ;;
esac
