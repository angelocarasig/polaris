#!/usr/bin/env bash
# register.sh: register demo.mp4 and each screenshot with `polaris proof add`,
# each screenshot with the row it takes in the PR body's screenshot tables.
#
# Reads shots.json in the pilot's work dir (printed by `register.sh --path`):
#   {"demo": {"title": "<what the video shows>", "caption": "<one line>"},
#    "shots": [{"file": "screens/<name>.png", "screen": "Loading", "group": "Reader",
#               "side": "branch", "result": "identical", "note": "...", "caption": "..."},
#              {"file": "/path/to/main/loading.png", "screen": "Loading", "group": "Reader", "side": "main"},
#              {"file": "screens/strip-1.png", "screen": "Chapter 8 to 9", "group": "Long strip", "step": 1}]}
# A shot is one side of a pair (side main or branch: the same screen on each
# build) or one frame of a sequence (step 1, 2, ...). file is relative to the
# work dir or absolute; caption is the image's alt text. A main shot's commit
# defaults to the order's base. result and note go on one shot of a row.
# Every screenshot demo.sh took must be listed. Checks the whole file first
# and registers nothing when any of it is wrong.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

load_config
shots="$WORK/shots.json"
if [ "${1:-}" = --path ]; then
	echo "$shots"
	exit 0
fi
[ $# -eq 0 ] || die "usage: register.sh [--path]"

video="$WORK/demo.mp4"
[ -s "$video" ] || die "$video not found: run compress.sh first"
[ -s "$WORK/screens.txt" ] || die "no screenshots recorded: run demo.sh first"
[ -f "$shots" ] || die "describe the demo and each screenshot in $shots first (see register.sh's header)"
jq -e 'type == "object"' "$shots" >/dev/null 2>&1 || die "$shots is not a JSON object"

problems=$(jq -r '
	def text($k): (.[$k] // "") | type == "string";
	(if ((.demo.title // "") | length) == 0 then "demo has no title" else empty end),
	(if ((.demo.caption // "") | length) == 0 then "demo has no caption" else empty end),
	(if ((.shots // []) | length) == 0 then "no shots listed" else empty end),
	((.shots // []) | to_entries[] | .key as $i | .value as $s
		| ("shot \($i + 1)" + (if ($s.file // "") != "" then " (\($s.file))" else "" end)) as $at
		| (if ($s.file // "") == "" then "\($at) has no file" else empty end),
		  (if ($s.screen // "") == "" then "\($at) has no screen" else empty end),
		  (if ($s.side == null) == ($s.step == null) then "\($at) needs side (main or branch) or step, not both or neither" else empty end),
		  (if $s.side != null and ($s.side | IN("main", "branch") | not) then "\($at) side is \($s.side | tojson): want main or branch" else empty end),
		  (if $s.step != null and (($s.step | type) != "number" or $s.step < 1 or $s.step != ($s.step | floor)) then "\($at) step is \($s.step | tojson): want 1, 2, ..." else empty end),
		  (if $s.result != null and ($s.result | IN("identical", "minor-difference", "existing-bug", "works", "changed", "broken") | not)
		   then "\($at) result is \($s.result | tojson): want identical, minor-difference, existing-bug, works, changed or broken" else empty end))
	' "$shots")
[ -z "$problems" ] || die "$shots: $(printf '%s' "$problems" | paste -sd ';' - | sed 's/;/; /g')"

# shot_path resolves a shot's file against the work dir.
shot_path() {
	case "$1" in
	/*) echo "$1" ;;
	*) echo "$WORK/$1" ;;
	esac
}

count=$(jq '.shots | length' "$shots")
i=0
while [ "$i" -lt "$count" ]; do
	file=$(shot_path "$(jq -r --argjson i "$i" '.shots[$i].file' "$shots")")
	[ -s "$file" ] || die "$shots: shot $((i + 1)) file $file not found"
	i=$((i + 1))
done
missing=""
while IFS= read -r name; do
	jq -e --arg a "screens/$name.png" --arg b "$WORK/screens/$name.png" 'any(.shots[]; .file == $a or .file == $b)' "$shots" >/dev/null ||
		missing="$missing $name"
done <"$WORK/screens.txt"
[ -z "$missing" ] || die "$shots lists no shot for:$missing"

base=$("$POLARIS_BIN" proof config --json | jq -r '.order_base // ""')
"$POLARIS_BIN" proof add "$video" --kind video --title "$(jq -r '.demo.title' "$shots")" --caption "$(jq -r '.demo.caption' "$shots")"

meta_dir="$WORK/meta"
rm -rf "$meta_dir"
mkdir -p "$meta_dir"
i=0
while [ "$i" -lt "$count" ]; do
	shot=$(jq -c --argjson i "$i" '.shots[$i]' "$shots")
	file=$(shot_path "$(jq -r '.file' <<<"$shot")")
	meta="$meta_dir/$((i + 1)).json"
	jq --arg base "$base" '
		{screen, group, side, step, result, note, commit}
		| if .side == "main" and .commit == null and $base != "" then .commit = $base else . end
		| with_entries(select(.value != null and .value != ""))' <<<"$shot" >"$meta"
	"$POLARIS_BIN" proof add "$file" --kind screenshot --title "$(basename "$file" .png)" \
		--caption "$(jq -r '.caption // ""' <<<"$shot")" --meta-json "$meta"
	i=$((i + 1))
done
