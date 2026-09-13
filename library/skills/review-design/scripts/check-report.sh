#!/bin/sh
# check-report.sh design-review.md: fails naming each required section that is missing, empty or malformed.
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
}
/^## / { current = substr($0, 4); seen[current] = 1; next }
/[^[:space:]]/ { if (current != "") body[current] = 1 }
current == "State chart" && /^```mermaid[[:space:]]*$/ { fence = 1; next }
current == "State chart" && fence && /^[[:space:]]*stateDiagram-v2[[:space:]]*$/ { chart = 1 }
current == "State chart" && /^```[[:space:]]*$/ { fence = 0 }
current == "Panel" && /^Not UI-facing: [^[:space:]]/ { notui = 1 }
current == "Panel" && /^\| *Reviewer *\| *Pick *\| *Why *\| *Tweak *\|/ { table = 1 }
current == "Panel" && table && /^\| *(UX designer|Average user|Power user) *\|/ { persona++ }
END {
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) fail("no \"## " want[i] "\" section")
		else if (!(want[i] in body)) fail("\"## " want[i] "\" is empty")
	}
	if ("State chart" in seen && !chart) fail("\"## State chart\" has no ```mermaid block starting stateDiagram-v2")
	if ("Panel" in seen && !notui && persona < 3) fail("\"## Panel\" needs the Reviewer | Pick | Why | Tweak table with the UX designer, Average user and Power user rows, or a line \"Not UI-facing: <why>\"")
	exit bad
}' "$file"
