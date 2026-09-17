#!/bin/sh
# check-report.sh design-review.md: fails naming each required section that is missing, empty, out of order or malformed.
set -u
file=${1:?usage: check-report.sh design-review.md}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
awk -v file="$file" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
BEGIN {
	n = split("Feasibility|Approach|Gotchas|State chart|Panel|Tests and proof", want, "|")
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
current == "State chart" && first {
	first = 0
	if ($0 ~ /^[[:space:]]*stateDiagram-v2$/) chart = 1
	else misplaced = 1
}
current == "State chart" && /^```mermaid$/ { first = 1 }
current == "Panel" && /^Not UI-facing: [^[:space:]]/ { notui = 1 }
current == "Panel" && /^\| *Reviewer *\| *Pick *\| *Why *\| *Tweak *\|/ { table = 1 }
current == "Panel" && table && match($0, /^\| *(UX designer|Average user|Power user) *\|/) {
	name = substr($0, RSTART, RLENGTH)
	gsub(/^\| *| *\|$/, "", name)
	personas[name] = 1
}
END {
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) fail("no \"## " want[i] "\" section")
		else if (!(want[i] in body)) fail("\"## " want[i] "\" is empty")
	}
	for (i = 2; i <= found; i++) {
		if (rank[order[i]] < rank[order[i - 1]]) {
			fail("sections out of order: \"## " order[i] "\" comes before \"## " order[i - 1] "\"")
			break
		}
	}
	if ("State chart" in seen && !chart) {
		if (misplaced) fail("\"## State chart\": stateDiagram-v2 must be the first line of the ```mermaid block")
		else fail("\"## State chart\" has no ```mermaid block starting stateDiagram-v2")
	}
	distinct = 0
	for (p in personas) distinct++
	if ("Panel" in seen && !notui && distinct < 3) fail("\"## Panel\" needs the Reviewer | Pick | Why | Tweak table with the UX designer, Average user and Power user rows, or a line \"Not UI-facing: <why>\"")
	exit bad
}' "$file"
