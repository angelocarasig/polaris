#!/usr/bin/env bash
# compress.sh: turn demo.sh's raw.mp4 into demo.mp4 (600px wide, 24 fps,
# H.264, no audio). Retries at -crf 32 if the result is over 10 MB, the
# limit for a GitHub attachment.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

load_config
need ffmpeg
raw="$WORK/raw.mp4"
out="$WORK/demo.mp4"
limit=$((10 * 1024 * 1024))
[ -s "$raw" ] || die "$raw not found: run demo.sh first"

encode() {
	ffmpeg -nostdin -y -loglevel error -i "$raw" -vf "scale=600:-2,fps=24" \
		-c:v libx264 -crf "$1" -preset slow -pix_fmt yuv420p -movflags +faststart -an "$out" ||
		die "ffmpeg failed at -crf $1"
}

size() {
	wc -c <"$1" | tr -d ' '
}

encode 28
if [ "$(size "$out")" -gt "$limit" ]; then
	log "demo.mp4 is over 10 MB at -crf 28; retrying at -crf 32"
	encode 32
fi
bytes=$(size "$out")
[ "$bytes" -le "$limit" ] || die "demo.mp4 is still $bytes bytes at -crf 32; shorten the flow"
log "wrote $out ($bytes bytes)"
