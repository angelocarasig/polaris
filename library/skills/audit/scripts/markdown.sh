#!/bin/sh
# markdown.sh <base>: lists each markdown file the change from <base> adds, committed or not, and exits 1 when there is any.
set -u
base=${1:?usage: markdown.sh <base>}
git rev-parse --verify --quiet "$base^{commit}" >/dev/null || {
	echo "markdown: $base is not a commit" >&2
	exit 2
}
cd "$(git rev-parse --show-toplevel)" || exit 2

findings=$({
	git -c core.quotePath=false diff --name-only --no-renames --diff-filter=A "$base" -- '*.md' '*.markdown' '*.MD'
	git -c core.quotePath=false ls-files --others --exclude-standard -- '*.md' '*.markdown' '*.MD'
} | LC_ALL=C sort -u | sed 's/$/: new markdown file/')

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
