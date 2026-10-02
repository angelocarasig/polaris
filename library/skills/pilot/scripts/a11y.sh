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
# Exits 1 when there are findings, and 2 for anything else that stops it: an unreadable config, no simulator, or
# AXe failing to read the screen, with AXe's own error message.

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
# Not load_config, which exits 1, the code for findings: every failure here exits 2.
check_order
read_config || die "the pilot's config could not be read"
need "$AXE"
udid=$(current_udid)

rows=$(mktemp)
errors=$(mktemp)
trap 'rm -f "$rows" "$errors"' EXIT
args=(describe-ui --agent --view full --udid "$udid")
for _ in $(seq 1 200); do
	# AXe prints its error envelope on stdout and exits non-zero when it
	# cannot read the screen, so keep stdout either way and report its
	# message. Its stderr stays out of the JSON.
	status=0
	page=$("$AXE" "${args[@]}" 2>"$errors") || status=$?
	if jq -e '.didError == true' <<<"$page" >/dev/null 2>&1; then
		die "axe could not read the screen: $(jq -r '.error.message // .error.code // "no message"' <<<"$page")"
	fi
	[ "$status" -eq 0 ] || die "axe ${args[*]} failed (exit $status): $(tail -n 5 "$errors") $(printf '%s\n' "$page" | tail -n 5)"
	jq -e . <<<"$page" >/dev/null 2>&1 || die "axe ${args[*]} printed no JSON: $(printf '%s\n' "$page" | tail -n 5)"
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
