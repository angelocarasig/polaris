#!/bin/sh
# run.sh [base]: runs every mechanical audit check on the change from base (default: the order's recorded base
# commit) to HEAD and prints the "## Mechanical checks" section of audit.md; exits 1 when any check has findings.
# Format and lint run in a throwaway worktree at HEAD, so the order's worktree is never touched.
set -u
POLARIS_BIN=${POLARIS_BIN:-polaris}
here=$(cd "$(dirname "$0")" && pwd)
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
	printf '\n### %s\n\n`%s`: ' "$1" "$2"
	if [ "$4" -eq 0 ]; then
		printf 'clean\n'
		return
	fi
	failed=1
	printf 'findings\n\n```\n%s\n```\n' "$3"
}

# matches <glob> <path>: the ratchet's glob rule; a glob with no slash
# matches the file name, one with a slash the whole path.
matches() {
	[ -z "$1" ] && return 0
	case "$1" in
	(*/*) target=$2 ;;
	(*) target=${2##*/} ;;
	esac
	case "$target" in
	($1) return 0 ;;
	esac
	return 1
}

# enforced <command> <glob> <label>: runs an [enforce] command over the
# changed files the glob matches, in a worktree at HEAD.
enforced() {
	cmd=$1 glob=$2 label=$3
	if [ -z "$cmd" ]; then
		printf '\n### %s\n\nNo `[enforce] %s` command is configured.\n' "$label" "$label"
		return
	fi
	files=""
	for f in $(git -c core.quotePath=false diff --name-only --no-renames --diff-filter=AM "$base" HEAD); do
		matches "$glob" "$f" && files="$files '$f'"
	done
	if [ -z "$files" ]; then
		printf '\n### %s\n\n`%s`: no changed file it covers\n' "$label" "$cmd"
		return
	fi
	tmp=$(mktemp -d) || exit 2
	git worktree add --quiet --detach "$tmp/head" HEAD >/dev/null 2>&1 || {
		echo "run: could not check out HEAD in a temporary worktree" >&2
		exit 2
	}
	line=$(printf '%s' "$cmd" | sed "s|{files}|$files|g")
	out=$(cd "$tmp/head" && sh -c "$line" 2>&1)
	status=$?
	if [ "$label" = format ]; then
		changed=$(git -C "$tmp/head" status --porcelain | sed 's/^.../not formatted: /')
		out=$changed
		status=0
		[ -n "$changed" ] && status=1
	fi
	git worktree remove --force "$tmp/head" >/dev/null 2>&1
	rm -rf "$tmp"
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
