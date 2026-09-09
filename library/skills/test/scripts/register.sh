#!/usr/bin/env bash
# register.sh: register the order's tests.md with `polaris proof add --kind
# tests`, with tests.json as its Meta. Run after a runner script.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: register.sh"
load_config
json="$WORK/tests.json"
md="$WORK/tests.md"
[ -s "$json" ] && [ -s "$md" ] || die "no results in $WORK: run detect.sh and its runner script first"

title=$(jq -r '
	if .note then "Tests: \(.note)"
	else "Tests: \(.passed) passed, \(.failed) failed" + (if .skipped > 0 then ", \(.skipped) skipped" else "" end)
	end' "$json")
"$POLARIS_BIN" proof add "$md" --kind tests --title "$title" --meta-json "$json"
