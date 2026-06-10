#!/usr/bin/env bash
# merge.sh: squash-merge the PR, but only at the head this worktree has
# pushed and checks.sh tested. Then record the merge in
# <state_dir>/land/<order>/merged and copy the tests result to
# <baseline_dir>/<merge sha>.json, so later orders show a coverage change.
# Prints "merged <merge sha>" ("merged" alone if GitHub was slow to report
# the merge commit). Exits 1, without merging, when a guard fails.
#
# It never passes --delete-branch: Polaris deletes the branch once GitHub
# reports the PR merged, and gh's local branch cleanup misbehaves in a
# worktree.
#
#   LAND_MERGE_WAIT  seconds to wait for GitHub to report the merge commit (default 30)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: merge.sh"
need gh
load_config
load_pr
require_clean

wait_s=${LAND_MERGE_WAIT:-30}
case "$wait_s" in
'' | *[!0-9]*) die "LAND_MERGE_WAIT must be whole seconds" ;;
esac

head=$(git_wt rev-parse HEAD)
[ -s "$WORK/tests.sha" ] || die "no local checks recorded: run checks.sh on this head first"
tested=$(cat "$WORK/tests.sha")
[ "$tested" = "$head" ] || die "checks.sh last ran on $tested, but HEAD is $head: run checks.sh again"

json=$(cd "$WORKTREE" && gh pr view "$PR" --json state,headRefOid) || die "gh pr view $PR failed"
state=$(jq -r '.state' <<<"$json")
[ "$state" = OPEN ] || die "PR #$PR is $state, not OPEN"
remote_head=$(jq -r '.headRefOid' <<<"$json")
[ "$remote_head" = "$head" ] || die "PR #$PR's head is $remote_head, but HEAD is $head: push first, or someone else pushed"

# --match-head-commit makes GitHub refuse the merge if the head moved after
# this check.
(cd "$WORKTREE" && gh pr merge "$PR" --squash --match-head-commit "$head") || die "gh pr merge $PR failed"
: >"$WORK/merged"

sha=""
waited=0
while :; do
	sha=$(cd "$WORKTREE" && gh pr view "$PR" --json state,mergeCommit \
		--jq 'if .state == "MERGED" then (.mergeCommit.oid // "") else "" end') || sha=""
	[ -z "$sha" ] || break
	[ "$waited" -lt "$wait_s" ] || break
	sleep 5
	waited=$((waited + 5))
done
case "$sha" in
'' | *[!0-9a-f]*)
	# The merge went through; only the baseline needs its SHA.
	log "PR #$PR merged, but GitHub reported no merge commit within ${wait_s}s; no coverage baseline written"
	echo merged
	exit 0
	;;
esac
printf '%s\n' "$sha" >"$WORK/merged"

if [ -s "$WORK/tests.json" ]; then
	mkdir -p "$BASELINE_DIR"
	cp "$WORK/tests.json" "$BASELINE_DIR/$sha.json"
	log "coverage baseline: $BASELINE_DIR/$sha.json"
fi
echo "merged $sha"
