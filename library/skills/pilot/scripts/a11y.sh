#!/usr/bin/env bash
# a11y.sh <screen>: the accessibility pass on the screen the leased
# simulator shows now. <screen> is its feature map id, used in finding ids.
#
# Reads every page of `axe describe-ui --agent --view full` and lists each
# control a user can act on that has no accessibility label, so VoiceOver
# has nothing to read:
#   <finding id>: <role> [<accessibility id>] (<actions>) has no accessibility label[ or id]
# The finding id is a11y:<screen>:<accessibility id>, or
# a11y:<screen>:<role>#<n> for the nth such control with no id, so it stays
# the same between runs. Findings also go to <work dir>/a11y/<screen>.txt.
# Exits 1 when there are findings, 2 when the screen cannot be read.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

die() {
	echo "pilot: a11y: $*" >&2
	exit 2
}

[ $# -eq 1 ] || die "usage: a11y.sh <screen>"
screen=$1
case "$screen" in
"" | *[!A-Za-z0-9._-]* | .* | -*) die "screen name \"$screen\" is not a feature map id" ;;
esac
load_config
need "$AXE"
udid=$(current_udid)

rows=$(mktemp)
trap 'rm -f "$rows"' EXIT
args=(describe-ui --agent --view full --udid "$udid")
for _ in $(seq 1 200); do
	page=$("$AXE" "${args[@]}") || die "axe ${args[*]} failed"
	if [ "$(jq -r '.didError == true' <<<"$page")" = true ]; then
		die "axe could not read the screen: $(jq -r '.error.message // .error.code // "no message"' <<<"$page")"
	fi
	# Rows are ref|actions|role|label|value|id. Observation rows (action
	# text) take no input, so they need no label.
	jq -r '.data.capture.targets[]? | split("|") | select(length >= 6)
		| select(.[1] != "" and .[1] != "text" and (.[3] | gsub("\\s"; "")) == "")
		| [.[2], .[5], .[1]] | @tsv' <<<"$page" >>"$rows"
	next=$(jq -r '.data.capture.nextRowOffset // empty' <<<"$page")
	[ -n "$next" ] || break
	snapshot=$(jq -r '.data.capture.snapshotID' <<<"$page")
	args=(describe-ui --agent --view full --udid "$udid" --snapshot-id "$snapshot" --row-offset "$next")
done

mkdir -p "$WORK/a11y"
out="$WORK/a11y/$screen.txt"
awk -F '\t' -v screen="$screen" '{
	role = $1; id = $2; actions = $3
	if (id != "") {
		printf "a11y:%s:%s: %s %s (%s) has no accessibility label\n", screen, id, role, id, actions
	} else {
		n[role]++
		printf "a11y:%s:%s#%d: %s (%s) has no accessibility label or id\n", screen, role, n[role], role, actions
	}
}' "$rows" >"$out"
if [ ! -s "$out" ]; then
	log "a11y: $screen: every control has a label"
	exit 0
fi
cat "$out"
exit 1
