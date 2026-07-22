#!/usr/bin/env bash
# start.sh: look up the order branch's PR, check the worktree is on its head
# branch, record it in <state_dir>/land/<order>/pr.json and clear the files
# an earlier land attempt left. Prints one line:
#   OPEN <number> <base> <branch>
#   MERGED <number> <merge sha>   (an earlier attempt already merged it)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: start.sh"
need_gh
load_config

json=$(cd "$WORKTREE" && gh pr view --json number,state,isDraft,baseRefName,headRefName,headRefOid,mergeCommit) ||
	die "gh pr view found no PR for the current branch"
current=$(git_wt rev-parse --abbrev-ref HEAD)
branch=$(jq -r '.headRefName' <<<"$json")
[ "$current" = "$branch" ] || die "the worktree is on $current, but the PR's head branch is $branch"

rm -f "$WORK/merged" "$WORK/tests.json" "$WORK/tests.sha"
printf '%s\n' "$json" >"$WORK/pr.json"
load_pr

state=$(jq -r '.state' <<<"$json")
case "$state" in
OPEN)
	[ "$(jq -r '.isDraft' <<<"$json")" != true ] || die "PR #$PR is still a draft"
	echo "OPEN $PR $BASE $BRANCH"
	;;
MERGED)
	sha=$(jq -r '.mergeCommit.oid // ""' <<<"$json")
	printf '%s\n' "$sha" >"$WORK/merged"
	echo "MERGED $PR $sha"
	;;
*) die "PR #$PR is $state" ;;
esac
