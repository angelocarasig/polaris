#!/usr/bin/env bash
# sim.sh up|ready|down: manage the order's own simulator, polaris-$POLARIS_ORDER_ID.
#
#   up     clone [proof.ios] golden_simulator, boot it, run axe doctor and the
#          readiness gate, and print the UDID
#   ready  run the readiness gate again (after launching an app)
#   down   shut down and delete the clone, then the order's derived build
#          output; safe to run any number of times, and still deletes the
#          clone by name when the config cannot be read
#
# The golden simulator is only ever cloned, never booted, changed or deleted.
# Always pair up with down in an EXIT trap:
#   trap '"$POLARIS_SKILL_DIR/scripts/sim.sh" down' EXIT

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

# sim_down deletes only devices named exactly $SIM_NAME, then the order's
# build output. It needs only check_order, so it still runs when the config
# cannot be read; WORK and DERIVED are then unset and skipped.
sim_down() {
	local udid
	for udid in $(sim_udids "$SIM_NAME"); do
		log "deleting $SIM_NAME ($udid)"
		xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true
		xcrun simctl delete "$udid" || log "could not delete $udid"
	done
	if [ -n "${WORK:-}" ]; then
		rm -f "$WORK/udid"
	fi
	if [ -n "${DERIVED:-}" ]; then
		[ "$DERIVED" = "$STATE_DIR/derived/$ORDER" ] || die "refusing to remove unexpected path $DERIVED"
		rm -rf -- "$DERIVED"
	else
		log "config unreadable; left the order's derived build output in place"
	fi
}

sim_up() {
	need "$AXE"
	[ "$IOS_GOLDEN" != "$SIM_NAME" ] || die "golden_simulator must not be named $SIM_NAME"
	[ -n "$(sim_udids "$IOS_GOLDEN")" ] ||
		die "golden simulator \"$IOS_GOLDEN\" not found (xcrun simctl list devices)"

	# A clone left by a crashed run is ours; replace it.
	sim_down

	local udid
	udid=$(xcrun simctl clone "$IOS_GOLDEN" "$SIM_NAME") || die "could not clone \"$IOS_GOLDEN\""
	echo "$udid" >"$WORK/udid"
	log "cloned \"$IOS_GOLDEN\" as $SIM_NAME ($udid)"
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
	# Never leak a clone: if the config cannot be read, still delete the
	# simulator by its exact name.
	check_order
	if ! read_config; then
		log "config unreadable or [proof.ios] missing; deleting $SIM_NAME by name"
	fi
	sim_down
	;;
*) die "usage: sim.sh up|ready|down" ;;
esac
