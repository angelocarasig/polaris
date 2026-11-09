#!/bin/sh
# check-report.sh code-review.md <base>: fails naming each required section that is missing, empty or out of order,
# each finding not marked blocking or non-blocking, and any other line in a section: a section holds "- " bullets
# (indented lines continue one) or None. The ## Coverage table must list every file `git diff --name-only
# <base>...HEAD` names, run from the worktree, each with who read it.
set -u
usage="usage: check-report.sh code-review.md <base>"
file=${1:?$usage}
base=${2:?$usage}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
changed=$(git diff --name-only "$base"...HEAD) || {
	echo "check-report: git diff --name-only $base...HEAD failed" >&2
	exit 2
}
printf '%s\n' "$changed" | awk -v file="$file" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
function trim(s) { gsub(/^[ \t`]+|[ \t`]+$/, "", s); return s }
BEGIN {
	n = split("Maintainability|SOLID|Platform APIs|Copied anti-patterns|API design", want, "|")
	for (i = 1; i <= n; i++) rank[want[i]] = i
}
FILENAME == "-" {
	if ($0 != "") files[++m] = $0
	next
}
{ sub(/[ \t\r]+$/, "") }
/^## / {
	current = substr($0, 4)
	seen[current] = 1
	if (current in rank) order[++found] = current
	next
}
current == "Coverage" && /^\|/ {
	split($0, cell, "|")
	path = trim(cell[2])
	if (path == "File" || path ~ /^:?-+:?$/) next
	covered[path] = trim(cell[3])
	next
}
/[^[:space:]]/ { if (current != "") body[current] = 1 }
(current in rank) && /^- / && $0 !~ /^- \*\*(blocking|non-blocking)\*\* / {
	fail("\"## " current "\": finding not marked **blocking** or **non-blocking**: " $0)
}
(current in rank) && /^[^-[:space:]]/ && $0 != "None." {
	fail("\"## " current "\": not a finding; write each as - **blocking** or - **non-blocking**, or None.: " $0)
}
END {
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) fail("no \"## " want[i] "\" section")
		else if (!(want[i] in body)) fail("\"## " want[i] "\" is empty; write None.")
	}
	for (i = 2; i <= found; i++) {
		if (rank[order[i]] < rank[order[i - 1]]) {
			fail("sections out of order: \"## " order[i] "\" comes before \"## " order[i - 1] "\"")
			break
		}
	}
	if (!("Coverage" in seen)) fail("no \"## Coverage\" section: a | File | Read by | table row for every changed file")
	for (i = 1; i <= m; i++) {
		if (!(files[i] in covered)) fail("\"## Coverage\" does not list " files[i] ": read it and add its row")
		else if (covered[files[i]] == "") fail("\"## Coverage\": " files[i] " has no reader")
	}
	exit bad
}' - "$file"
