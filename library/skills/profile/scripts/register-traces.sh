#!/bin/sh
# register-traces.sh --screen <screen> --main <main.png> --branch <branch.png> [--group <instrument>]
#                    [--result <result>] [--note <one sentence>] [--main-commit <sha>] [--branch-commit <sha>]
#
# Registers one pair of Instruments captures (instruments-shot.sh) as screenshot proof for the PR body's Performance
# section: the same screen's trace at the base commit (--main) and at head (--branch), one under the other in a folded
# "Show the Instruments traces" table. --screen names the row in plain words ("Cover strip, idle 20 s"), --group the
# instrument template the rows sit under (default "Instruments"), and --result and --note the row's verdict: result is
# identical, minor-difference, existing-bug, works, changed or broken, and note one short sentence on what differs.
# --main-commit is the commit the base trace was recorded at, by default the order's base; --branch-commit the commit
# the branch trace was recorded at, by default the worktree's HEAD. The PR links each capture to its commit.
#
# Checks every argument first and registers nothing when one is wrong. The meta files go to
# <state_dir>/profile/<order>/<holder>/traces/.

set -eu

POLARIS_BIN=${POLARIS_BIN:-polaris}

die() {
	echo "register-traces: $*" >&2
	exit 1
}

usage="usage: register-traces.sh --screen <screen> --main <main.png> --branch <branch.png> [--group <instrument>] [--result <result>] [--note <one sentence>] [--main-commit <sha>] [--branch-commit <sha>]"
screen="" main="" branch="" group="Instruments" result="" note="" commit="" branch_commit=""
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "$usage"
	case "$1" in
	--screen) screen=$2 ;;
	--main) main=$2 ;;
	--branch) branch=$2 ;;
	--group) group=$2 ;;
	--result) result=$2 ;;
	--note) note=$2 ;;
	--main-commit) commit=$2 ;;
	--branch-commit) branch_commit=$2 ;;
	*) die "$usage" ;;
	esac
	shift 2
done
[ -n "$screen" ] || die "no --screen: name the screen the traces recorded, in plain words"
[ -n "$main" ] && [ -n "$branch" ] || die "give both --main and --branch: one capture of the trace at the base, one at head"
for shot in "$main" "$branch"; do
	case "$shot" in
	*.png) ;;
	*) die "$shot is not a .png: capture it with instruments-shot.sh" ;;
	esac
	[ -s "$shot" ] || die "capture $shot not found"
done
case "$result" in
"" | identical | minor-difference | existing-bug | works | changed | broken) ;;
*) die "result \"$result\" is not identical, minor-difference, existing-bug, works, changed or broken" ;;
esac
case "$commit" in
"") ;;
*[!0-9a-f]*) die "--main-commit \"$commit\" is not a commit SHA" ;;
esac
case "$branch_commit" in
"") ;;
*[!0-9a-f]*) die "--branch-commit \"$branch_commit\" is not a commit SHA" ;;
esac

command -v jq >/dev/null 2>&1 || die "jq not found on PATH"
order=${POLARIS_ORDER_ID:-}
holder=${POLARIS_AGENT_ID:-${POLARIS_TASK_KEY:-}}
[ -n "$order" ] || die "POLARIS_ORDER_ID is not set: run inside a Polaris session"
[ -n "$holder" ] || die "neither POLARIS_AGENT_ID nor POLARIS_TASK_KEY is set: run inside an agent or stage session"
for name in "$order" "$holder"; do
	case "$name" in
	*[!A-Za-z0-9._-]* | .* | -*) die "\"$name\" is not a safe directory name" ;;
	esac
done
config=$("$POLARIS_BIN" proof config --json) || die "polaris proof config --json failed"
state_dir=$(printf '%s' "$config" | jq -r '.state_dir')
case "$state_dir" in
/*) ;;
*) die "state_dir \"$state_dir\" is not an absolute path" ;;
esac
[ -n "$commit" ] || commit=$(printf '%s' "$config" | jq -r '.order_base // ""')

dir="$state_dir/profile/$order/$holder/traces"
mkdir -p "$dir"
slug=$(printf '%s' "$screen" | tr -cs 'A-Za-z0-9' '-' | sed 's/^-//; s/-$//' | tr '[:upper:]' '[:lower:]')
[ -n "$slug" ] || slug=trace

# meta writes the row fields of one side to a file and prints its path.
meta() {
	file="$dir/$slug-$1.json"
	jq -n --arg screen "$screen" --arg group "$group" --arg side "$1" --arg result "$2" --arg note "$3" --arg commit "$4" '
		{screen: $screen, group: $group, side: $side, section: "performance", result: $result, note: $note, commit: $commit}
		| with_entries(select(.value != ""))' >"$file"
	echo "$file"
}

main_meta=$(meta main "" "" "$commit")
branch_meta=$(meta branch "$result" "$note" "$branch_commit")
"$POLARIS_BIN" proof add "$main" --kind screenshot --title "$group: $screen on main" \
	--caption "$group on main: $screen" --meta-json "$main_meta"
"$POLARIS_BIN" proof add "$branch" --kind screenshot --title "$group: $screen on the branch" \
	--caption "$group on the branch: $screen" --meta-json "$branch_meta"
