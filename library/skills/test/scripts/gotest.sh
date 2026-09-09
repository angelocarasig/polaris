#!/usr/bin/env bash
# gotest.sh [--from-json <dir>] [--base <sha>] [-- <go test args>]
#
# Runs `go test -json -coverprofile=... ./...` (or the given go test args) in
# the worktree, records the output in the order's raw/ folder, and writes
# tests.json and tests.md (see lib.sh finish). Failing tests are results,
# not errors: it exits 0 whenever go test produced results.
#
#   --from-json <dir>  parse recorded outputs instead of running go test:
#                      test.json, and optionally cover.out and packages.json
#                      (`go list -e -json=ImportPath,Dir`)
#   --base <sha>       the commit to compare coverage with (default: the
#                      merge base with origin's default branch)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

usage="usage: gotest.sh [--from-json <dir>] [--base <sha>] [-- <go test args>]"
from=""
base=""
while [ $# -gt 0 ]; do
	case "$1" in
	--from-json)
		[ $# -ge 2 ] || die "$usage"
		from=$(from_json_dir "$2")
		shift 2
		;;
	--base)
		[ $# -ge 2 ] || die "$usage"
		base=$2
		shift 2
		;;
	--)
		shift
		break
		;;
	*) die "$usage" ;;
	esac
done
load_config

if [ -z "$from" ]; then
	need go
	rm -rf "$RAW"
	mkdir -p "$RAW"
	[ $# -gt 0 ] || set -- ./...
	# go list takes only the package patterns, not go test's flags.
	patterns=()
	for arg in "$@"; do
		case "$arg" in
		-*) ;;
		*) patterns+=("$arg") ;;
		esac
	done
	log "running go test -json $* in $WORKTREE"
	rc=0
	(cd "$WORKTREE" && go test -json -coverprofile="$RAW/cover.out" "$@") \
		>"$RAW/test.json" 2>"$RAW/stderr.txt" || rc=$?
	if [ ${#patterns[@]} -gt 0 ]; then
		(cd "$WORKTREE" && go list -e -json=ImportPath,Dir "${patterns[@]}") \
			>"$RAW/packages.json" 2>/dev/null || true
	fi
	if ! grep -q '"Action"' "$RAW/test.json"; then
		tail -n 40 "$RAW/stderr.txt" >&2
		die "go test produced no results (exit $rc); full output: $RAW/stderr.txt"
	fi
	from=$RAW
fi

[ -f "$from/test.json" ] || die "$from/test.json not found"
cover=null
if [ -s "$from/cover.out" ]; then
	# Statement coverage over every block, counted once even when several
	# packages' profiles list it.
	cover=$(awk '$1 != "mode:" && NF == 3 { stmts[$1] = $2; if ($3 > 0) hit[$1] = 1 }
		END {
			for (k in stmts) { total += stmts[k]; if (k in hit) covered += stmts[k] }
			printf "{\"covered\":%d,\"total\":%d}\n", covered, total
		}' "$from/cover.out")
fi
packages=$from/packages.json
[ -f "$packages" ] || packages=/dev/null

jq -n -R -L "$SCRIPTS" --slurpfile packages "$packages" --argjson cover "$cover" \
	--argjson roots "$(roots_json)" -f "$SCRIPTS/gotest.jq" <"$from/test.json" |
	finish "$base"
