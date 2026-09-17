#!/bin/sh
# check-report.sh gather.md: fails naming each required section that is missing, empty or out of order.
set -u
file=${1:?usage: check-report.sh gather.md}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
awk -v file="$file" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
BEGIN {
	n = split("Affected code|Examples to copy|Docs and tests|History|Outside research|Screens|Open questions", want, "|")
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
END {
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) fail("no \"## " want[i] "\" section")
		else if (!(want[i] in body)) fail("\"## " want[i] "\" is empty; write None. and what you checked")
	}
	for (i = 2; i <= found; i++) {
		if (rank[order[i]] < rank[order[i - 1]]) {
			fail("sections out of order: \"## " order[i] "\" comes before \"## " order[i - 1] "\"")
			break
		}
	}
	exit bad
}' "$file"
