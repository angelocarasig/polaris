#!/usr/bin/env bash
# at-commit.sh [--commit <sha>] [--copy <path>]... -- <command> [<arg>...]
#
# Runs a command at another commit, with your new files in place: checks out the commit (default: the order's
# recorded base) in a throwaway worktree, copies each --copy path from your worktree into it at the same place, runs
# the command there with its arguments exactly as given (wrap shell syntax in sh -c '...'), and exits with the
# command's status. The tester shows a new test fails at the base;
# the chronicler shows a new check fails on the commit with the mistake, then passes at HEAD. The last line on stderr
# says how the command exited and where. The checkout is removed however the script ends. Exits 125 when it cannot
# set up the run: a bad commit, a missing file, no checkout.
# Written for the macOS system bash (3.2).

set -euo pipefail

POLARIS_BIN=${POLARIS_BIN:-polaris}
usage="usage: at-commit.sh [--commit <sha>] [--copy <path>]... -- <command> [<arg>...]"

die() {
	echo "at-commit: $*" >&2
	exit 125
}

commit="" copies=()
while [ $# -gt 0 ]; do
	case "$1" in
	--) shift; break ;;
	--commit | --copy)
		[ $# -ge 2 ] || die "$usage"
		if [ "$1" = --commit ]; then commit=$2; else copies+=("$2"); fi
		shift 2
		;;
	*) die "$usage" ;;
	esac
done
# What is left is the command, word by word.
[ $# -gt 0 ] || die "no command to run: give it after --"

worktree=${POLARIS_WORKTREE:-$(git rev-parse --show-toplevel)}
if [ -z "$commit" ]; then
	command -v jq >/dev/null 2>&1 || die "jq not found on PATH"
	commit=$("$POLARIS_BIN" proof config --json | jq -r '.order_base // ""') || die "polaris proof config --json failed"
	[ -n "$commit" ] || die "no --commit given, and the order has no recorded base commit"
fi
sha=$(git -C "$worktree" rev-parse --verify --quiet "$commit^{commit}") || die "$commit is not a commit"
# ${copies[@]+...}: bash 3.2 calls an empty array unbound under set -u.
for path in ${copies[@]+"${copies[@]}"}; do
	case "$path" in
	/* | ../* | */../* | ..) die "$path is not a path inside the worktree" ;;
	esac
	[ -f "$worktree/$path" ] || die "$path not found in $worktree"
done

tmp=""
cleanup() {
	[ -n "$tmp" ] || return 0
	git -C "$worktree" worktree remove --force "$tmp/at" >/dev/null 2>&1 || true
	rm -rf "$tmp"
	git -C "$worktree" worktree prune >/dev/null 2>&1 || true
	tmp=""
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

tmp=$(mktemp -d "${TMPDIR:-/tmp}/at-commit.XXXXXX")
git -C "$worktree" worktree add --quiet --detach "$tmp/at" "$sha" >/dev/null 2>&1 ||
	die "could not check out $commit in a temporary worktree"
for path in ${copies[@]+"${copies[@]}"}; do
	mkdir -p "$tmp/at/$(dirname "$path")"
	cp "$worktree/$path" "$tmp/at/$path"
done

status=0
(cd "$tmp/at" && "$@") || status=$?
cleanup
echo "at-commit: $* exited $status at $(git -C "$worktree" rev-parse --short "$sha")" >&2
exit "$status"
