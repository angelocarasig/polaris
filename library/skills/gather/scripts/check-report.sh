#!/bin/sh
# check-report.sh gather.md: fails naming each required section that is missing or empty.
set -u
file=${1:?usage: check-report.sh gather.md}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
awk -v file="$file" '
BEGIN {
	n = split("Affected code|Examples to copy|Docs and tests|History|Outside research|Screens|Open questions", want, "|")
}
/^## / { current = substr($0, 4); seen[current] = 1; next }
/[^[:space:]]/ { if (current != "") body[current] = 1 }
END {
	bad = 0
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) {
			printf "check-report: %s has no \"## %s\" section\n", file, want[i] > "/dev/stderr"
			bad = 1
		} else if (!(want[i] in body)) {
			printf "check-report: %s: \"## %s\" is empty; write None. and what you checked\n", file, want[i] > "/dev/stderr"
			bad = 1
		}
	}
	exit bad
}' "$file"
