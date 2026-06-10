#!/usr/bin/env bash
# rebase.sh: fetch the PR's base, rebase the order branch onto it and push
# the result with a lease. Prints one line:
#   rebased <head sha>   exit 0: the branch is on the base and pushed
#   conflict             exit 2: the rebase conflicted and was aborted, so
#                        the branch is unchanged
# Any other failure (fetch, a rejected push) exits 1.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: rebase.sh"
load_config
load_pr
require_clean

git_wt fetch --quiet --no-tags "$REMOTE" "$BASE" || die "git fetch $REMOTE $BASE failed"
if ! git_wt rebase --quiet "$REMOTE/$BASE" >"$WORK/rebase.log" 2>&1; then
	git_wt rebase --abort >/dev/null 2>&1 || true
	log "rebase onto $REMOTE/$BASE conflicted; aborted (details: $WORK/rebase.log)"
	echo conflict
	exit 2
fi
# The lease is the remote-tracking ref of the last push, so a push someone
# else made to the branch since then is refused instead of overwritten.
git_wt push --quiet --force-with-lease "$REMOTE" "$BRANCH" ||
	die "push of $BRANCH was refused: the remote branch has commits this worktree lacks"
echo "rebased $(git_wt rev-parse HEAD)"
