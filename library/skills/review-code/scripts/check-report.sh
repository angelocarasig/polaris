#!/bin/sh
# check-report.sh code-review.md: fails naming each required section that is missing, empty or out of order,
# and each finding not marked blocking or non-blocking.
set -u
file=${1:?usage: check-report.sh code-review.md}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
awk -v file="$file" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
BEGIN {
	n = split("Maintainability|SOLID|Platform APIs|Copied anti-patterns|API design", want, "|")
	for (i = 1; i <= n; i++) rank[want[i]] = i
}
{ sub(/[ \t\r]+$/, "") }
/^## / {
	current = substr($0, 4)
	seen[current] = 1
	if (current in rank) order[++found] = current
	next
}
/[^[:space:]]/ { if (current != "") body[current] = 1 }
(current in rank) && /^- / && $0 !~ /^- \*\*(blocking|non-blocking)\*\* / {
	fail("\"## " current "\": finding not marked **blocking** or **non-blocking**: " $0)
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
	exit bad
}' "$file"
