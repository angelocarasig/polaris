#!/usr/bin/env bash
# register.sh [--group unit|ui] [--name <row name>]: register the order's
# tests.md with `polaris proof add --kind tests`, with tests.json as its
# Meta. Run after a runner script.
#
# --group is the PR body's tests table section the run goes in: unit (the
# default) or ui, for a UI test scheme or plan. --name is the run's row in
# it, such as "Full suite" (the default) or the test class a UI run
# covered.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

usage="usage: register.sh [--group unit|ui] [--name <row name>]"
group=unit
name="Full suite"
while [ $# -gt 0 ]; do
	case "$1" in
	--group | --name)
		[ $# -ge 2 ] || die "$usage"
		case "$1" in
		--group) group=$2 ;;
		--name) name=$2 ;;
		esac
		shift 2
		;;
	*) die "$usage" ;;
	esac
done
case "$group" in
unit | ui) ;;
*) die "--group is \"$group\": want unit or ui" ;;
esac
[ -n "$name" ] || die "--name is empty"

load_config
json="$WORK/tests.json"
md="$WORK/tests.md"
[ -s "$json" ] && [ -s "$md" ] || die "no results in $WORK: run detect.sh and its runner script first"

meta="$WORK/tests.meta.json"
jq --arg group "$group" --arg name "$name" '. + {group: $group, name: $name}' "$json" >"$meta"
title=$(jq -r '
	if .note then "Tests: \(.note)"
	else "Tests: \(.passed) passed, \(.failed) failed" + (if .skipped > 0 then ", \(.skipped) skipped" else "" end)
	end' "$json")
"$POLARIS_BIN" proof add "$md" --kind tests --title "$title" --meta-json "$meta"
