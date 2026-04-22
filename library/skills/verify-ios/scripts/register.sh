#!/usr/bin/env bash
# register.sh: register demo.mp4 and every screenshot with `polaris proof add`.
#
# Reads one-line captions from captions.tsv in the order's verify-ios work
# dir (printed by `register.sh --path`), one per output:
#   demo<TAB><caption for the video>
#   <screenshot-name><TAB><caption>
# Fails, registering nothing, if any caption is missing.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

load_config
captions="$WORK/captions.tsv"
if [ "${1:-}" = --path ]; then
	echo "$captions"
	exit 0
fi
[ $# -eq 0 ] || die "usage: register.sh [--path]"

video="$WORK/demo.mp4"
[ -s "$video" ] || die "$video not found: run compress.sh first"
[ -s "$WORK/screens.txt" ] || die "no screenshots recorded: run demo.sh first"
[ -f "$captions" ] || die "write captions to $captions first (name<TAB>caption per line)"

caption_for() {
	awk -F '\t' -v name="$1" '$1 == name { sub(/^[^\t]*\t/, ""); print; exit }' "$captions"
}

missing=""
for name in demo $(cat "$WORK/screens.txt"); do
	[ -n "$(caption_for "$name")" ] || missing="$missing $name"
done
[ -z "$missing" ] || die "missing captions in $captions for:$missing"

flow=$(cat "$WORK/flow.txt" 2>/dev/null || echo demo)
"$POLARIS_BIN" proof add "$video" --kind video --title "Demo: $flow" --caption "$(caption_for demo)"
while IFS= read -r name; do
	"$POLARIS_BIN" proof add "$WORK/screens/$name.png" --kind screenshot \
		--title "$name" --caption "$(caption_for "$name")"
done <"$WORK/screens.txt"
