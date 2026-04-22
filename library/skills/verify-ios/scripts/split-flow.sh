#!/usr/bin/env bash
# split-flow.sh <flow-file> <out-dir>: split an AXe flow on its
# `# screenshot: <name>` markers.
#
# Each marker ends a chunk. Chunks are written to <out-dir>/NN.txt as AXe
# batch files, and one line per chunk is printed:
#   <chunk-file><TAB><screenshot-name>
# <chunk-file> is - when the chunk has no steps (nothing to run before the
# screenshot), and <screenshot-name> is empty for steps after the last marker.
#
# A flow is an AXe batch file: one step per line, # comments, `sleep <s>`, and
# never --udid (demo.sh passes it). Screenshot names are [A-Za-z0-9._-] only
# and must be unique.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 2 ] || die "usage: split-flow.sh <flow-file> <out-dir>"
flow=$1
out=$2
[ -f "$flow" ] || die "flow file $flow not found"
mkdir -p "$out"
rm -f "$out"/[0-9][0-9].txt

marker='^[[:space:]]*#[[:space:]]*screenshot:[[:space:]]*(.*[^[:space:]])[[:space:]]*$'
index=0
steps=0
seen=" "
lineno=0
chunk=""

start_chunk() {
	index=$((index + 1))
	steps=0
	chunk=$(printf '%s/%02d.txt' "$out" "$index")
	: >"$chunk"
}

# end_chunk prints the chunk's line; an empty chunk is reported as -.
end_chunk() {
	local file=$chunk
	if [ "$steps" -eq 0 ]; then
		rm -f "$chunk"
		file=-
	fi
	printf '%s\t%s\n' "$file" "$1"
}

start_chunk
while IFS= read -r line || [ -n "$line" ]; do
	lineno=$((lineno + 1))
	line=${line%$'\r'}
	if [[ $line =~ $marker ]]; then
		name=${BASH_REMATCH[1]}
		case "$name" in
		*[!A-Za-z0-9._-]* | .*) die "$flow:$lineno: screenshot name \"$name\" must use only A-Z a-z 0-9 . _ -" ;;
		esac
		case "$seen" in
		*" $name "*) die "$flow:$lineno: duplicate screenshot name \"$name\"" ;;
		esac
		seen="$seen$name "
		end_chunk "$name"
		start_chunk
		continue
	fi
	case "$line" in
	*--udid*) die "$flow:$lineno: flows must not contain --udid" ;;
	esac
	echo "$line" >>"$chunk"
	trimmed=${line#"${line%%[![:space:]]*}"}
	case "$trimmed" in
	'' | '#'*) ;;
	*) steps=$((steps + 1)) ;;
	esac
done <"$flow"

[ "$seen" != " " ] || die "$flow has no '# screenshot: <name>' markers"
if [ "$steps" -gt 0 ]; then
	end_chunk ""
else
	rm -f "$chunk"
fi
