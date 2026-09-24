#!/bin/sh
# run.sh [base]: runs every mechanical audit check on the change from base (default: the order's recorded base
# commit) to HEAD and prints the "## Mechanical checks" section of audit.md; exits 1 when any check has findings.
# Format and lint run in a throwaway worktree at HEAD, so the order's worktree is never touched; it is removed
# however run.sh ends.
set -u
POLARIS_BIN=${POLARIS_BIN:-polaris}
here=$(cd "$(dirname "$0")" && pwd)
bt=$(printf '\140')
fence="$bt$bt$bt"
tmp=""

# cleanup removes the throwaway worktree and its temporary directory, if there are any.
cleanup() {
	[ -n "$tmp" ] || return 0
	git worktree remove --force "$tmp/head" >/dev/null 2>&1
	rm -rf "$tmp"
	git worktree prune >/dev/null 2>&1
	tmp=""
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

command -v jq >/dev/null || {
	echo "run: jq is not installed" >&2
	exit 2
}
config=$("$POLARIS_BIN" proof config --json) || {
	echo "run: polaris proof config --json failed" >&2
	exit 2
}
base=${1:-$(printf '%s' "$config" | jq -r '.order_base // ""')}
[ -n "$base" ] || {
	echo "run: no base given, and the order has no recorded base commit; pass one" >&2
	exit 2
}
git rev-parse --verify --quiet "$base^{commit}" >/dev/null || {
	echo "run: $base is not a commit" >&2
	exit 2
}
cd "$(git rev-parse --show-toplevel)" || exit 2

failed=0
# section <title> <command shown> <output> <status>
section() {
	printf '\n### %s\n\n%s%s%s: ' "$1" "$bt" "$2" "$bt"
	if [ "$4" -eq 0 ]; then
		printf 'clean\n'
		return
	fi
	failed=1
	printf 'findings\n\n%s\n%s\n%s\n' "$fence" "$3" "$fence"
}

# fill <command> <files>: the command with each {files} replaced by the quoted file list.
fill() {
	rest=$1 filled=""
	while :; do
		case $rest in
		*"{files}"*)
			filled="$filled${rest%%"{files}"*}$2"
			rest=${rest#*"{files}"}
			;;
		*)
			printf '%s' "$filled$rest"
			return
			;;
		esac
	done
}

# enforced <command> <glob> <label>: runs an [enforce] command over the files the commits change that the glob
# matches, in a worktree at HEAD. A format command that fails is a finding; one that succeeds must change nothing.
enforced() {
	cmd=$1 glob=$2 label=$3
	if [ -z "$cmd" ]; then
		printf '\n### %s\n\nNo %s[enforce] %s%s command is configured.\n' "$label" "$bt" "$label" "$bt"
		return
	fi
	files=$(git diff -z --name-only --no-renames --diff-filter=AM "$base" HEAD | xargs -0 sh "$here/quote.sh" "$glob")
	if [ -z "$files" ]; then
		printf '\n### %s\n\n%s%s%s: no changed file it covers\n' "$label" "$bt" "$cmd" "$bt"
		return
	fi
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/audit.XXXXXX") || exit 2
	git worktree add --quiet --detach "$tmp/head" HEAD >/dev/null 2>&1 || {
		echo "run: could not check out HEAD in a temporary worktree" >&2
		exit 2
	}
	line=$(fill "$cmd" "$files")
	out=$(cd "$tmp/head" && sh -c "$line" 2>&1)
	status=$?
	if [ "$label" = format ]; then
		if [ "$status" -ne 0 ]; then
			out="format command failed (exit $status):
$out"
		else
			out=$(git -C "$tmp/head" status --porcelain | sed 's/^.../not formatted: /')
			[ -n "$out" ] && status=1
		fi
	fi
	cleanup
	section "$label" "$line" "$out" "$status"
}

printf '## Mechanical checks\n\nBase %s, head %s.\n' "$(git rev-parse --short "$base")" "$(git rev-parse --short HEAD)"

out=$(sh "$here/comments.sh" "$base")
section "No comments" "comments.sh $base" "$out" $?
out=$(sh "$here/markdown.sh" "$base")
section "New markdown" "markdown.sh $base" "$out" $?
out=$(sh "$here/hygiene.sh" "$base")
section "Hygiene" "hygiene.sh $base" "$out" $?
out=$("$POLARIS_BIN" enforce commits --base "$base" 2>&1)
section "Commits" "polaris enforce commits --base $base" "$out" $?
out=$("$POLARIS_BIN" enforce ratchet --base "$base" 2>&1)
section "Ratchet" "polaris enforce ratchet --base $base" "$out" $?
enforced "$(printf '%s' "$config" | jq -r '.enforce.format // ""')" "$(printf '%s' "$config" | jq -r '.enforce.format_glob // ""')" format
enforced "$(printf '%s' "$config" | jq -r '.enforce.lint // ""')" "$(printf '%s' "$config" | jq -r '.enforce.lint_glob // ""')" lint

exit "$failed"
