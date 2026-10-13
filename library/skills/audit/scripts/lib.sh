# shellcheck shell=sh
# lib.sh: what the audit's checks judge, shared by comments.sh, markdown.sh and hygiene.sh. Source it; do not run it.
#
# The change is the commits from the base to HEAD, the same tree run.sh's format and lint commands see, plus new
# files not yet committed (untracked, or only staged), which an agent may have forgotten to commit. An uncommitted
# edit of a tracked file is not judged. File names are read one per line: a name holding a newline is not supported.

# start_audit <script> <base> [<head>]: checks the base is a commit (or a tree, such as the empty tree to judge
# everything) and the head a commit, sets base and head, and moves to the repository's top. The head is HEAD unless
# given; a given head is judged alone, without the working tree's uncommitted files.
start_audit() {
	base=$2
	head=${3:-HEAD}
	git rev-parse --verify --quiet "$base^{tree}" >/dev/null || {
		echo "$1: $base is not a commit or tree" >&2
		exit 2
	}
	git rev-parse --verify --quiet "$head^{commit}" >/dev/null || {
		echo "$1: $head is not a commit" >&2
		exit 2
	}
	cd "$(git rev-parse --show-toplevel)" || exit 2
}

# committed <diff filter> [pathspec...]: the files the commits from the base to the head change, by --diff-filter.
committed() {
	filter=$1
	shift
	git -c core.quotePath=false diff --name-only --no-renames --diff-filter="$filter" "$base" "$head" -- "$@"
}

# uncommitted_new <pathspec>...: the new files not in HEAD, untracked or only staged, sorted.
uncommitted_new() {
	{
		git -c core.quotePath=false ls-files --others --exclude-standard -- "$@"
		git -c core.quotePath=false diff --cached --name-only --no-renames --diff-filter=A HEAD -- "$@"
	} | LC_ALL=C sort -u
}

# changed: each added or modified file as "<new> <path>": the committed ones (new 0), then, when the head is HEAD,
# the uncommitted new ones (new 1).
changed() {
	committed AM | sed 's/^/0 /'
	[ "$head" = HEAD ] || return 0
	uncommitted_new . | sed 's/^/1 /'
}

# added <new> <path>: the -U0 diff of the lines the change adds to path: from the base to the head, or all of a new
# uncommitted file.
added() {
	if [ "$1" = 1 ]; then
		git diff --no-color --no-ext-diff --no-index -U0 /dev/null "$2"
		return 0
	fi
	git diff --no-color --no-ext-diff -U0 "$base" "$head" -- "$2"
}

# content <new> <path>: path's text as judged: at the head, or the file itself when it is new and uncommitted.
content() {
	if [ "$1" = 1 ]; then
		cat -- "$2"
	else
		git show "$head:$2"
	fi
}
