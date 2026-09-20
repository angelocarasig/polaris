#!/bin/sh
# hygiene.sh <base>: lists the debug prints and TEMP-style markers the change from <base> adds, as path:line: kind: text,
# and each dependency or schema file it changes, as path: kind; exits 1 when there is any.
set -u
base=${1:?usage: hygiene.sh <base>}
git rev-parse --verify --quiet "$base^{commit}" >/dev/null || {
	echo "hygiene: $base is not a commit" >&2
	exit 2
}
cd "$(git rev-parse --show-toplevel)" || exit 2

# debug prints the pattern of a file's debug output calls, or nothing.
debug() {
	case "$1" in
	*.swift) echo '(^|[^.[:alnum:]_])(print|debugPrint|dump|NSLog)\(' ;;
	*.go) echo '(^|[^.[:alnum:]_])println\(|spew\.Dump\(' ;;
	*.ts | *.tsx | *.js | *.jsx | *.mjs | *.cjs) echo 'console\.(log|debug|trace)\(|(^|[^[:alnum:]_])debugger[[:space:]]*;?$' ;;
	*.py) echo '(^|[^.[:alnum:]_])breakpoint\(|pdb\.set_trace\(' ;;
	*.kt | *.java) echo 'System\.out\.print|printStackTrace\(' ;;
	esac
}

findings=$(git -c core.quotePath=false diff --name-only --no-renames --diff-filter=AM "$base" -- | while IFS= read -r path; do
	case "${path##*/}" in
	(package.json | package-lock.json | pnpm-lock.yaml | yarn.lock | go.mod | go.sum | Package.swift | Package.resolved | Podfile | Podfile.lock | Cartfile | Cartfile.resolved | Gemfile | Gemfile.lock | requirements.txt | pyproject.toml | Cargo.toml | Cargo.lock | build.gradle | build.gradle.kts)
		echo "$path: dependencies changed"
		;;
	esac
	case "$path" in
	(*.sql | */migrations/* | *.xcdatamodel/* | *.xcdatamodeld/* | *.prisma | */schema.graphql)
		echo "$path: schema changed"
		;;
	esac
	git diff --no-color --no-ext-diff -U0 "$base" -- "$path" | DEBUG=$(debug "$path") awk -v path="$path" '
	BEGIN { debug = ENVIRON["DEBUG"] }
	/^\+\+\+ / || /^--- / { next }
	/^@@/ { match($0, /\+[0-9]+/); line = substr($0, RSTART + 1, RLENGTH - 1) + 0; next }
	/^\+/ {
		text = substr($0, 2)
		kind = ""
		if (debug != "" && text ~ debug) kind = "debug print"
		else if (text ~ /(^|[^[:alnum:]_])(TEMP|HACK|XXX|FIXME|TODO)([^[:alnum:]_]|$)/) kind = "temporary marker"
		if (kind != "") {
			sub(/^[[:space:]]+/, "", text)
			print path ":" line ": " kind ": " text
		}
		line++
	}'
done)

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
