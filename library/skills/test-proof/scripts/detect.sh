#!/usr/bin/env bash
# detect.sh: print the runner script to use for the worktree, first match wins:
#   xcresult  [proof.ios] is configured and an .xcodeproj or .xcworkspace exists
#   gotest    go.mod at the worktree root
#   junit     package.json depends on vitest or jest-junit
#   none      anything else
# Run "$S/<runner>.sh" with the printed name.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: detect.sh"
load_config

has_xcode() {
	local entry
	for entry in "$WORKTREE"/*.xcodeproj "$WORKTREE"/*.xcworkspace "$WORKTREE"/*/*.xcodeproj "$WORKTREE"/*/*.xcworkspace; do
		[ -d "$entry" ] && return 0
	done
	return 1
}

if [ "$HAS_IOS" = true ] && has_xcode; then
	echo xcresult
elif [ -f "$WORKTREE/go.mod" ]; then
	echo gotest
elif [ -f "$WORKTREE/package.json" ] &&
	jq -e '[.dependencies, .devDependencies] | map(keys? // []) | add | any(. == "vitest" or . == "jest-junit")' \
		"$WORKTREE/package.json" >/dev/null 2>&1; then
	echo junit
else
	echo none
fi
