#!/usr/bin/env bash
# report.sh <outcome> <message>: report the land stage's one outcome to
# Polaris as a non-blocking stage_message. Polaris fails the land stage for
# every outcome but merged. The exit status (0 for merged, 1 otherwise) is
# only for the caller.
#
#   merged                the PR is squash-merged (needs merge.sh's record)
#   conflict              the rebase onto the base conflicted: Polaris adds resolve
#   ci_failed             checks still fail after 2 fixes, ci.sh timed out,
#                         or landing broke some other way: back to review
#   unaddressed_comments  a review thread is unresolved: back to review
#
# A session reports once: a second call fails without emitting, because
# Polaris reads only the last stage_message as the outcome.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 2 ] || die "usage: report.sh <merged|conflict|ci_failed|unaddressed_comments> <message>"
outcome=$1
message=$2
case "$outcome" in
merged | conflict | ci_failed | unaddressed_comments) ;;
*) die "unknown outcome \"$outcome\": use merged, conflict, ci_failed or unaddressed_comments" ;;
esac
[ -n "$message" ] || die "the message is empty"
load_config

marker="$WORK/reported.$SESSION"
[ ! -e "$marker" ] || die "this session already reported $(cat "$marker"); a land stage reports one outcome"
if [ "$outcome" = merged ]; then
	[ -e "$WORK/merged" ] || die "no merge recorded in $WORK: merged is only reported after merge.sh succeeds"
elif [ -e "$WORK/merged" ]; then
	die "the PR is merged: report merged, not $outcome"
fi

payload=$(jq -cn --arg m "$message" --arg o "$outcome" '{message: $m, blocking: false, outcome: $o}')
"$POLARIS_BIN" event emit --session "$SESSION" stage_message --payload "$payload" ||
	die "polaris event emit failed"
printf '%s\n' "$outcome" >"$marker"
echo "reported $outcome"
[ "$outcome" = merged ]
