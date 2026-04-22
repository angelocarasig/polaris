#!/usr/bin/env bash
# junit.sh [--from-json <dir>] [--base <sha>] [--report <junit.xml>] [--coverage-summary <file>]
#
# Runs the project's vitest or jest tests with a JUnit reporter (or reads an
# existing --report), records the XML in the order's raw/ folder, and writes
# tests.json and tests.md (see lib.sh finish). Failing tests are results, not
# errors: it exits 0 whenever there is a JUnit report.
#
#   --from-json <dir>         parse recorded outputs instead: junit.xml, and
#                             optionally coverage-summary.json
#   --base <sha>              the commit to compare coverage with
#   --report <file>           an existing JUnit XML file; nothing is run
#   --coverage-summary <file> an istanbul json-summary for coverage_pct
#                             (default: coverage/coverage-summary.json when
#                             this run wrote it)

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

usage="usage: junit.sh [--from-json <dir>] [--base <sha>] [--report <junit.xml>] [--coverage-summary <file>]"
from=""
base=""
report=""
summary=""
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "$usage"
	case "$1" in
	--from-json) from=$(from_json_dir "$2") ;;
	--base) base=$2 ;;
	--report) report=$2 ;;
	--coverage-summary) summary=$2 ;;
	*) die "$usage" ;;
	esac
	shift 2
done
need xmllint
load_config

# exec_prefix prints the command that runs a package binary with the
# project's package manager.
exec_prefix() {
	if [ -f "$WORKTREE/pnpm-lock.yaml" ]; then
		echo "pnpm exec"
	elif [ -f "$WORKTREE/yarn.lock" ]; then
		echo "yarn"
	else
		echo "npx --no-install"
	fi
}

if [ -z "$from" ]; then
	rm -rf "$RAW"
	mkdir -p "$RAW"
	touch "$RAW/started"
	if [ -n "$report" ]; then
		case "$report" in /*) ;; *) report="$WORKTREE/$report" ;; esac
		[ -f "$report" ] || die "JUnit report $report not found"
		cp "$report" "$RAW/junit.xml"
	else
		pkg="$WORKTREE/package.json"
		[ -f "$pkg" ] || die "no package.json in $WORKTREE: pass --report <junit.xml>"
		read -r -a run <<<"$(exec_prefix)"
		rc=0
		if jq -e '[.dependencies, .devDependencies] | map(keys? // []) | add | index("vitest")' "$pkg" >/dev/null; then
			log "running vitest with the junit reporter (log: $RAW/test.log)"
			(cd "$WORKTREE" && "${run[@]}" vitest run --reporter=default --reporter=junit \
				--outputFile.junit="$RAW/junit.xml") >"$RAW/test.log" 2>&1 || rc=$?
		elif jq -e '[.dependencies, .devDependencies] | map(keys? // []) | add | index("jest-junit")' "$pkg" >/dev/null; then
			log "running jest with jest-junit (log: $RAW/test.log)"
			(cd "$WORKTREE" && JEST_JUNIT_OUTPUT_DIR="$RAW" JEST_JUNIT_OUTPUT_NAME=junit.xml \
				"${run[@]}" jest --ci --reporters=default --reporters=jest-junit) >"$RAW/test.log" 2>&1 || rc=$?
		else
			die "package.json has neither vitest nor jest-junit: run the tests with a JUnit reporter and pass --report <junit.xml>"
		fi
		if [ ! -s "$RAW/junit.xml" ]; then
			tail -n 40 "$RAW/test.log" >&2
			die "the test run (exit $rc) wrote no JUnit report; full log: $RAW/test.log"
		fi
	fi
	if [ -z "$summary" ] && [ -n "$(find "$WORKTREE/coverage/coverage-summary.json" -newer "$RAW/started" 2>/dev/null)" ]; then
		summary="$WORKTREE/coverage/coverage-summary.json"
	fi
	if [ -n "$summary" ]; then
		cp "$summary" "$RAW/coverage-summary.json" || die "coverage summary $summary not readable"
	fi
	from=$RAW
fi

xml=$from/junit.xml
[ -f "$xml" ] || die "$xml not found"
xmllint --noout "$xml" 2>/dev/null || die "$xml is not well-formed XML"

# x evaluates an XPath 1.0 expression to a string.
x() {
	xmllint --xpath "$1" "$xml" 2>/dev/null || true
}

failed_case='//testcase[failure or error]'
totals=$(jq -cn \
	--arg tests "$(x "count(//testcase)")" \
	--arg failed "$(x "count($failed_case)")" \
	--arg skipped "$(x "count(//testcase[skipped and not(failure or error)])")" \
	--arg suites_time "$(x 'string(/testsuites/@time)')" \
	--arg sum_time "$(x 'sum(//testsuite[not(ancestor::testsuite)]/@time)')" \
	'{tests: ($tests | tonumber), failed: ($failed | tonumber), skipped: ($skipped | tonumber),
	  time: (($suites_time | tonumber?) // ($sum_time | tonumber?) // 0)}')

cases="$WORK/junit-cases.json"
: >"$cases"
count=$(jq -r .failed <<<"$totals")
i=1
while [ "$i" -le "$count" ]; do
	c="($failed_case)[$i]"
	f="($c/failure|$c/error)[1]"
	jq -cn \
		--arg classname "$(x "string($c/@classname)")" \
		--arg name "$(x "string($c/@name)")" \
		--arg file "$(x "string($c/@file)")" \
		--arg line "$(x "string($c/@line)")" \
		--arg message "$(x "string($f/@message)")" \
		--arg body "$(x "string($f)")" \
		'{classname: $classname, name: $name, file: $file, line: $line, message: $message, body: $body}' >>"$cases"
	i=$((i + 1))
done

coverage=$from/coverage-summary.json
[ -f "$coverage" ] || coverage=/dev/null
jq -n -L "$SCRIPTS" --argjson totals "$totals" --slurpfile cases "$cases" \
	--slurpfile coverage "$coverage" --argjson roots "$(roots_json)" -f "$SCRIPTS/junit.jq" |
	finish "$base"
rm -f "$cases"
