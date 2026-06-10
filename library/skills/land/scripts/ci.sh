#!/usr/bin/env bash
# ci.sh: wait, within a time limit, for the PR's CI checks on its current
# head. Prints one line:
#   none     exit 0: no checks appeared within the grace period, so CI is skipped
#   passed   exit 0: every check passed
#   failed   exit 1: followed by one "FAIL <name> <link>" line per failed check
#   timeout  exit 4: checks were still pending at the limit, followed by one
#                    "PENDING <name> <link>" line per pending check
# Any other failure exits 2.
#
# The limit is per head: the deadline is kept in <state_dir>/land/<order>/,
# so running ci.sh again for the same head doesn't extend it.
#
#   LAND_CI_TIMEOUT   seconds to wait for checks to finish (default 1800)
#   LAND_CI_GRACE     seconds to wait for checks to appear (default 30)
#   LAND_CI_INTERVAL  seconds between polls (default 10)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

fail() {
	echo "land: $*" >&2
	exit 2
}

[ $# -eq 0 ] || fail "usage: ci.sh"
need gh
load_config
load_pr

limit=${LAND_CI_TIMEOUT:-1800}
grace=${LAND_CI_GRACE:-30}
interval=${LAND_CI_INTERVAL:-10}
case "$limit:$grace:$interval" in
*[!0-9:]* | :* | *::* | *:) fail "LAND_CI_TIMEOUT, LAND_CI_GRACE and LAND_CI_INTERVAL must be whole seconds" ;;
esac
[ "$interval" -gt 0 ] || fail "LAND_CI_INTERVAL must be at least 1"

head=$(git_wt rev-parse HEAD)
now=$(date +%s)
deadline=""
if [ -s "$WORK/ci.deadline" ]; then
	read -r saved_head saved_deadline <"$WORK/ci.deadline" || true
	[ "${saved_head:-}" != "$head" ] || deadline=${saved_deadline:-}
fi
case "$deadline" in
'' | *[!0-9]*)
	deadline=$((now + limit))
	printf '%s %s\n' "$head" "$deadline" >"$WORK/ci.deadline"
	;;
esac

# The rollup covers the PR's head commit. Checks for a just-pushed head can
# take a moment to register, hence the grace period.
waited=0
while :; do
	count=$(cd "$WORKTREE" && gh pr view "$PR" --json statusCheckRollup --jq '.statusCheckRollup | length') ||
		fail "gh pr view $PR failed"
	[ "$count" = 0 ] || break
	if [ "$waited" -ge "$grace" ]; then
		log "no checks reported on PR #$PR after ${grace}s; skipping CI"
		echo none
		exit 0
	fi
	sleep 5
	waited=$((waited + 5))
done

while :; do
	# gh exits non-zero while checks pend or fail; the JSON says which.
	checks=$(cd "$WORKTREE" && gh pr checks "$PR" --json name,bucket,link 2>"$WORK/ci.err") || true
	if [ -z "$checks" ] && grep -q "no checks reported" "$WORK/ci.err"; then
		echo none
		exit 0
	fi
	jq -e 'type == "array"' >/dev/null 2>&1 <<<"$checks" ||
		fail "gh pr checks $PR returned no check list: $(head -n 5 "$WORK/ci.err")"

	pending=$(jq -r '.[] | select(.bucket == "pending") | "PENDING \(.name) \(.link)"' <<<"$checks")
	if [ -z "$pending" ]; then
		failures=$(jq -r '.[] | select(.bucket == "fail" or .bucket == "cancel") | "FAIL \(.name) \(.link)"' <<<"$checks")
		if [ -z "$failures" ]; then
			echo passed
			exit 0
		fi
		echo failed
		printf '%s\n' "$failures"
		exit 1
	fi
	if [ "$(date +%s)" -ge "$deadline" ]; then
		log "checks on PR #$PR still pending at the ${limit}s limit"
		echo timeout
		printf '%s\n' "$pending"
		exit 4
	fi
	sleep "$interval"
done
