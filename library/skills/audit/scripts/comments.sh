#!/bin/sh
# comments.sh <base>: lists each comment the change from <base> adds, as path:line: text, and exits 1 when there is any.
# A Swift file's header, the // block its first lines hold, is not a finding.
set -u
base=${1:?usage: comments.sh <base>}
git rev-parse --verify --quiet "$base^{commit}" >/dev/null || {
	echo "comments: $base is not a commit" >&2
	exit 2
}
cd "$(git rev-parse --show-toplevel)" || exit 2

# kind prints how a file writes comments: slash (// and /* */), hash (#),
# css (/* */), html (<!-- -->), sql (-- and /* */) or none.
kind() {
	case "$1" in
	*.html | *.htm | *.xml | *.xhtml | *.svg | *.plist | *.storyboard | *.xib | *.vue | *.svelte) echo html ;;
	*.sql) echo sql ;;
	*.swift | *.go | *.ts | *.tsx | *.js | *.jsx | *.mjs | *.cjs | *.kt | *.kts | *.java | *.c | *.h | *.cc | *.cpp | *.hpp | *.m | *.mm | *.rs | *.cs | *.dart | *.scss | *.proto) echo slash ;;
	*.py | *.rb | *.sh | *.bash | *.zsh | *.yml | *.yaml | *.toml | *.pl | */Makefile | Makefile | */Dockerfile | Dockerfile) echo hash ;;
	*.css) echo css ;;
	*) echo none ;;
	esac
}

# quotes prints the string delimiters a file's language uses besides ".
quotes() {
	case "$1" in
	*.ts | *.tsx | *.js | *.jsx | *.mjs | *.cjs) echo "sq bt" ;;
	*.go) echo "bt" ;;
	*.py | *.rb | *.sh | *.bash | *.zsh | *.yml | *.yaml | *.toml | *.pl | *.sql) echo "sq" ;;
	*) echo "" ;;
	esac
}

findings=$(git -c core.quotePath=false diff --name-only --no-renames --diff-filter=AM "$base" -- | while IFS= read -r path; do
	lang=$(kind "$path")
	[ "$lang" = none ] && continue
	[ -f "$path" ] || continue
	header=0
	case "$path" in
	(*.swift) header=$(awk '/^[[:space:]]*\/\// { n = NR; next } { exit } END { print n + 0 }' "$path") ;;
	esac
	git diff --no-color --no-ext-diff -U0 "$base" -- "$path" | awk -v path="$path" -v lang="$lang" -v header="$header" -v quotes="$(quotes "$path")" '
	function stripped(s) {
		gsub(/"([^"\\]|\\.)*"/, "\"\"", s)
		if (quotes ~ /sq/) gsub(/\047([^\047\\]|\\.)*\047/, "\047\047", s)
		if (quotes ~ /bt/) gsub(/`[^`]*`/, "``", s)
		return s
	}
	function comment(s, n) {
		s = stripped(s)
		if (lang == "slash") {
			if (s ~ /^[[:space:]]*\/\/go:/ || s ~ /^[[:space:]]*\/\/ \+build/) return 0
			return s ~ /\/\// || s ~ /\/\*/ || s ~ /^[[:space:]]*\*([[:space:]]|\/|$)/
		}
		if (lang == "hash") {
			if (n == 1 && s ~ /^#!/) return 0
			gsub(/\$\{?#/, "", s)
			return s ~ /#/
		}
		if (lang == "html") return s ~ /<!--/ || s ~ /^[[:space:]]*-->/
		if (lang == "sql") return s ~ /--/ || s ~ /\/\*/
		return s ~ /\/\*/ || s ~ /^[[:space:]]*\*([[:space:]]|\/|$)/
	}
	/^\+\+\+ / || /^--- / { next }
	/^@@/ {
		match($0, /\+[0-9]+/)
		line = substr($0, RSTART + 1, RLENGTH - 1) + 0
		next
	}
	/^\+/ {
		text = substr($0, 2)
		if (line > header && comment(text, line)) {
			sub(/^[[:space:]]+/, "", text)
			print path ":" line ": " text
		}
		line++
	}'
done)

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
