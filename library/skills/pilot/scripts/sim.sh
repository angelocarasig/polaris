#!/usr/bin/env bash
# sim.sh up|ready|down: manage the simulator this session leases from Polaris.
#
#   up     lease a clone of [proof.ios] golden_simulator (`polaris sim
#          acquire --wait`, which queues behind other orders when every
#          simulator is taken), boot it, run axe doctor and the readiness
#          gate, and print the UDID
#   ready  run the readiness gate again (after launching an app)
#   down   release the lease, so Polaris deletes the clone, then delete the
#          derived build output; safe to run any number of times
#
# The lease, udid and build output belong to this session's holder
# (POLARIS_AGENT_ID, else POLARIS_TASK_KEY): a pilot and a tester of one
# order each lease their own simulator.
#
# Polaris clones and deletes simulators; this script never does. The golden
# simulator is only ever cloned, never booted, changed or deleted. Always
# pair up with down in an EXIT trap:
#   trap '"$POLARIS_SKILL_DIR/scripts/sim.sh" down' EXIT
# A lease left by a crash ends when the session's stage or agent does.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

# sim_down releases the lease recorded by up, then removes the holder's build
# output. It needs only check_order, so it still runs when the config cannot
# be read; WORK and DERIVED are then unset and skipped.
sim_down() {
	if [ -n "${WORK:-}" ] && [ -s "$WORK/lease" ]; then
		local lease
		lease=$(cat "$WORK/lease")
		log "releasing simulator lease $lease"
		"$POLARIS_BIN" sim release "$lease" >/dev/null ||
			log "could not release $lease; Polaris releases it when this session's stage or agent ends"
		rm -f "$WORK/lease" "$WORK/udid"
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
	# A lease left by a crashed run is ours; give it back first.
	sim_down
	mkdir -p "$WORK"

	local lease udid
	lease=$("$POLARIS_BIN" sim acquire --wait) || die "could not lease a simulator (see polaris sim acquire above)"
	udid=$(jq -r '.udid' <<<"$lease")
	jq -r '.lease_id' <<<"$lease" >"$WORK/lease"
	echo "$udid" >"$WORK/udid"
	log "leased $(jq -r '.name' <<<"$lease") ($udid)"
	xcrun simctl boot "$udid" || die "could not boot $udid"
	xcrun simctl bootstatus "$udid" -b >/dev/null || die "simulator $udid did not finish booting"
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
