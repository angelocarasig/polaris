#!/usr/bin/env bash
# demo.sh <flow>: relaunch the app build.sh installed, then record a video of
# the flow on the leased simulator and take a screenshot at each
# `# screenshot: <name>` marker.
#
# <flow> is a path, or a flow name looked up as .polaris/proof/flows/<name>
# (then <name>.txt) in the order's worktree, then in flows_dir.
# Outputs, under the pilot's work dir (<state_dir>/pilot/<order>/<holder>):
#   raw.mp4          the uncompressed recording (compress.sh makes demo.mp4)
#   screens/<n>.png  one per marker
#   screens.txt      the screenshot names, in flow order (read by register.sh)
#   flow.txt         the flow's name (read by register.sh)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 1 ] || die "usage: demo.sh <flow-file-or-name>"
load_config
need "$AXE"
udid=$(current_udid)

resolve_flow() {
	local dir candidate
	if [ -f "$1" ]; then
		echo "$1"
		return
	fi
	for dir in "$WORKTREE/.polaris/proof/flows" "$FLOWS_DIR"; do
		for candidate in "$dir/$1" "$dir/$1.txt"; do
			if [ -f "$candidate" ]; then
				echo "$candidate"
				return
			fi
		done
	done
	die "flow $1 not found in $WORKTREE/.polaris/proof/flows or $FLOWS_DIR"
}
flow=$(resolve_flow "$1")

# Every recording starts from a fresh launch of the build, as flows assume,
# whatever exploring left on the screen.
[ -s "$WORK/bundle_id" ] || die "no app built for $HOLDER: run build.sh first"
bundle_id=$(cat "$WORK/bundle_id")
xcrun simctl terminate "$udid" "$bundle_id" >/dev/null 2>&1 || true
xcrun simctl launch "$udid" "$bundle_id" >/dev/null || die "simctl launch $bundle_id failed"
wait_axe_ready "$udid"

screens="$WORK/screens"
chunks="$WORK/chunks"
raw="$WORK/raw.mp4"
rm -rf "$screens" "$chunks"
rm -f "$raw" "$WORK/screens.txt" "$WORK/flow.txt"
mkdir -p "$screens"
plan=$("$(dirname "$0")/split-flow.sh" "$flow" "$chunks")

recorder=""
# stop_recording sends SIGINT so AXe finishes the MP4. Non-interactive bash
# starts background jobs with SIGINT ignored; AXe still sees it, but fall back
# to SIGTERM (which AXe also finishes on) rather than wait forever.
stop_recording() {
	local i
	if [ -n "$recorder" ] && kill -0 "$recorder" 2>/dev/null; then
		kill -INT "$recorder"
		for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
			kill -0 "$recorder" 2>/dev/null || break
			[ "$i" -lt 20 ] || kill -TERM "$recorder" 2>/dev/null || true
			sleep 0.5
		done
		wait "$recorder" || log "record-video exited nonzero; see $WORK/record.log"
	fi
	recorder=""
}
trap stop_recording EXIT

log "recording $flow"
"$AXE" record-video --udid "$udid" --fps 15 --output "$raw" >"$WORK/record.log" 2>&1 &
recorder=$!
sleep 1
kill -0 "$recorder" 2>/dev/null || die "record-video did not start: $(cat "$WORK/record.log")"

while IFS=$'\t' read -r chunk name; do
	if [ "$chunk" != - ]; then
		# </dev/null: the loop reads the plan on stdin; axe must not eat it.
		"$AXE" batch --udid "$udid" --file "$chunk" </dev/null ||
			die "flow step failed in $chunk (from $flow); fix the flow or the app"
	fi
	if [ -n "$name" ]; then
		"$AXE" screenshot --udid "$udid" --output "$screens/$name.png" </dev/null >/dev/null ||
			die "screenshot $name failed"
		echo "$name" >>"$WORK/screens.txt"
		log "screenshot $name"
	fi
done <<<"$plan"

stop_recording
[ -s "$raw" ] || die "recording $raw is missing or empty; see $WORK/record.log"
basename "$flow" .txt >"$WORK/flow.txt"
log "recorded $raw"
