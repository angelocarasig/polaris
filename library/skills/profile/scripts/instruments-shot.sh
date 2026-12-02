#!/bin/sh
# instruments-shot.sh <trace> <out.png>
#
# Captures the Instruments window of a recorded trace as a PNG, for the PR body's Performance section. It opens the
# trace in Instruments in the background (open -g), waits until it has loaded, dismisses the "What's New" window,
# sizes the window to 1600 by 1000, zooms the timeline to fit the recording, captures the window alone
# (screencapture -l, which needs no focus and sees a covered window), then closes it without saving and quits
# Instruments when it was not running before. The trace is never changed.
#
# Zoom to Fit is the one step that cannot run in the background: Instruments enables its menu only while it is the
# active app. So the script waits until no one has typed or moved the mouse for 2 seconds, activates Instruments,
# clicks View > Zoom > Zoom to Fit and gives the focus back to the app that had it, in well under a second. Input
# that arrived meanwhile went to Instruments (a key typed into its track filter empties the timeline), so the
# window is then reopened and zoomed again, up to 3 times. When zooming fails it warns and captures the timeline
# as it is.
#
# Needs macOS with Xcode's Instruments, the Screen Recording and Accessibility permissions for the app running the
# agent, and an unlocked session. Without them it exits 1 with a message saying which; usage errors exit 2. A
# capture is optional proof: go on without it.
#
# INSTRUMENTS_SHOT_TIMEOUT is how many seconds to wait for the window (default 90).

set -eu

die() {
	echo "instruments-shot: $*" >&2
	exit 1
}

warn() {
	echo "instruments-shot: $*" >&2
}

usage() {
	echo "usage: instruments-shot.sh <trace> <out.png>" >&2
	exit 2
}

[ $# -eq 2 ] || usage
trace=${1%/}
out=$2
case "$trace" in
*.trace) ;;
*) die "$trace is not an Instruments trace: want a .trace bundle" ;;
esac
[ -d "$trace" ] || die "trace $trace not found"
case "$out" in
*.png) ;;
*) die "$out does not end in .png" ;;
esac
out_dir=$(dirname -- "$out")
[ -d "$out_dir" ] || die "folder $out_dir not found: create it first"
[ "$(uname -s)" = Darwin ] || die "Instruments runs only on macOS"
for tool in open osascript screencapture swiftc ioreg sips; do
	command -v "$tool" >/dev/null 2>&1 || die "$tool not found on PATH: install Xcode and its command line tools"
done

trace=$(cd -- "$trace" && pwd)
out="$(cd -- "$out_dir" && pwd)/$(basename -- "$out")"
title=$(basename -- "$trace" .trace)
timeout=${INSTRUMENTS_SHOT_TIMEOUT:-90}
here=$(cd -- "$(dirname -- "$0")" && pwd)

tmp=$(mktemp -d "${TMPDIR:-/tmp}/instruments-shot.XXXXXX")
opened=""
was_running=""
pgrep -x Instruments >/dev/null 2>&1 && was_running=1

# window_name prints the accessibility name of the trace's window, "<title> - Run 1" with an en dash, or nothing.
window_name() {
	osascript - "$title" <<'EOF' 2>/dev/null || true
on run argv
	set t to item 1 of argv
	set runTitle to t & " " & (character id 8211) & " "
	tell application "System Events"
		if not (exists process "Instruments") then return ""
		tell process "Instruments"
			repeat with w in windows
				set n to name of w
				if n is t or n starts with runTitle then return n
			end repeat
		end tell
	end tell
	return ""
end run
EOF
}

# close_window closes the trace's window without saving.
close_window() {
	name=$(window_name)
	[ -n "$name" ] || return 0
	osascript - "$name" <<'EOF' >/dev/null 2>&1 || warn "could not close the Instruments window \"$name\": close it by hand"
on run argv
	set n to item 1 of argv
	tell application "System Events" to tell process "Instruments"
		click (first button of window n whose subrole is "AXCloseButton")
		repeat 20 times
			delay 0.25
			if not (exists window n) then return
			if exists sheet 1 of window n then
				click (first button of sheet 1 of window n whose name starts with "Don")
				return
			end if
		end repeat
	end tell
end run
EOF
	opened=""
	tries=0
	while [ -n "$(window_id)" ] && [ "$tries" -lt 10 ]; do
		sleep 0.5
		tries=$((tries + 1))
	done
}

cleanup() {
	[ -z "$opened" ] || close_window
	if [ -z "$was_running" ]; then
		osascript <<'EOF' >/dev/null 2>&1 || true
tell application "System Events"
	if exists process "Instruments" then
		if (count of windows of process "Instruments") is 0 then tell application id "com.apple.dt.Instruments" to quit
	end if
end tell
EOF
	fi
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

swiftc -O -o "$tmp/window" "$here/instruments-window.swift" >"$tmp/swiftc.log" 2>&1 ||
	die "could not build instruments-window.swift: $(tail -n 5 "$tmp/swiftc.log")"
helper="$tmp/window"

"$helper" locked && die "the login session is locked or not on the console: a window can only be captured in an unlocked session"
"$helper" access || die "could not create image from display: the app running the agent has no Screen Recording permission (System Settings > Privacy & Security > Screen Recording), or needs a restart after it was given"

# window_id prints the Quartz id of the trace's window, or nothing.
window_id() {
	"$helper" windows Instruments | awk -F '\t' -v t="$title" '$2 == 0 && $3 == t { print $1; exit }'
}

# idle_ms prints the milliseconds since the last keyboard or mouse input.
idle_ms() {
	ioreg -c IOHIDSystem -d 4 | awk '/HIDIdleTime/ { printf "%d\n", $NF / 1000000; exit }'
}

[ -z "$(window_id)" ] || die "an Instruments window named \"$title\" is open already: close it first"

# open_trace opens the trace in the background and sets id and name once it has loaded.
open_trace() {
	open -g -a Instruments "$trace" || die "Instruments could not open $trace"
	opened=1
	waited=0
	while [ "$waited" -lt "$timeout" ]; do
		id=$(window_id)
		name=$(window_name)
		# The run's name joins the title once the trace has loaded.
		case "$name" in
		"$title"?*) [ -z "$id" ] || return 0 ;;
		esac
		sleep 1
		waited=$((waited + 1))
	done
	die "the Instruments window for $title never appeared in ${timeout}s"
}

# wait_idle waits up to 30 s for 2 s without keyboard or mouse input, and fails when it never came.
wait_idle() {
	waited=0
	while [ "$(idle_ms)" -lt 2000 ]; do
		[ "$waited" -lt 30 ] || return 1
		sleep 1
		waited=$((waited + 1))
	done
}

# zoom_to_fit activates Instruments just long enough to click Zoom to Fit, then gives the focus back. It prints ok,
# or disabled when the menu item never enabled.
zoom_to_fit() {
	osascript - "$name" <<'EOF' 2>/dev/null || echo disabled
on run argv
	set n to item 1 of argv
	set outcome to "disabled"
	tell application "System Events"
		set previous to ""
		try
			set previous to bundle identifier of first application process whose frontmost is true
		end try
		try
			tell process "Instruments"
				perform action "AXRaise" of window n
				set frontmost to true
				set fit to menu item "Zoom to Fit" of menu 1 of menu item "Zoom" of menu 1 of menu bar item "View" of menu bar 1
				repeat 40 times
					if enabled of fit then
						click fit
						set outcome to "ok"
						exit repeat
					end if
					delay 0.05
				end repeat
			end tell
		end try
	end tell
	if previous is not "" and previous is not "com.apple.dt.Instruments" then
		try
			tell application id previous to activate
		end try
	end if
	return outcome
end run
EOF
}

attempt=1
while :; do
	open_trace
	osascript <<'EOF' >/dev/null 2>&1 || true
tell application "System Events" to tell process "Instruments"
	repeat with w in (windows whose name starts with "What")
		try
			click button 1 of w
		end try
	end repeat
end tell
EOF
	sized=$(osascript - "$name" <<'EOF' 2>/dev/null || true
on run argv
	set n to item 1 of argv
	tell application "System Events" to tell process "Instruments"
		repeat 20 times
			try
				set size of window n to {1600, 1000}
			end try
			delay 0.25
			try
				if (size of window n) is {1600, 1000} then return "ok"
			end try
		end repeat
	end tell
	return "failed"
end run
EOF
	)
	[ "$sized" = ok ] || warn "could not size the window to 1600x1000: capturing it at its own size"

	if ! wait_idle; then
		warn "someone kept typing for 30 s: capturing the timeline without zooming it to fit"
		break
	fi
	started=$(date +%s)
	zoomed=$(zoom_to_fit)
	elapsed_ms=$((($(date +%s) - started + 1) * 1000))
	case "$zoomed" in
	ok)
		# Input since the activation went to Instruments, which may have changed what it shows.
		[ "$(idle_ms)" -lt "$elapsed_ms" ] || break
		[ "$attempt" -lt 3 ] || {
			warn "input kept arriving while Instruments was active: check the shot shows the whole timeline"
			break
		}
		warn "input arrived while Instruments was active: reopening the trace"
		close_window
		attempt=$((attempt + 1))
		;;
	*)
		warn "could not zoom the timeline to fit: capturing it as it is"
		break
		;;
	esac
done
sleep 1

capture_denied="could not create image from display: the app running the agent has no Screen Recording permission (System Settings > Privacy & Security > Screen Recording)"
if ! screencapture -x -o -l "$id" "$out" >"$tmp/capture.log" 2>&1; then
	grep -q "could not create image" "$tmp/capture.log" && die "$capture_denied"
	die "screencapture failed: $(cat "$tmp/capture.log")"
fi
if grep -q "could not create image" "$tmp/capture.log"; then
	die "$capture_denied"
fi
[ -s "$out" ] || die "screencapture wrote no image to $out"

# The PR shows base and head side by side, so keep what a reviewer reads
# there: the timeline's tracks and the heaviest stack trace, the top band
# of the 1600x1000 window. The whole window stays beside it as
# <out>-full.png. INSTRUMENTS_SHOT_CROP=0 keeps the whole window as out.
if [ "${INSTRUMENTS_SHOT_CROP:-1}" != 0 ]; then
	full="${out%.png}-full.png"
	cp "$out" "$full"
	if ! sips -c 372 1364 --cropOffset 88 236 "$full" --out "$out" >"$tmp/crop.log" 2>&1; then
		die "cropping the capture failed: $(cat "$tmp/crop.log")"
	fi
fi
echo "$out"
