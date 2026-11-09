#!/bin/sh
# check-report.sh report.md timeline.json: fails naming what the chronicler's ## Polaris reflection lacks: the section,
# any of its ### areas, an area that is empty, a finding without "Evidence:" and "Fix:", a ### Cost that says None,
# a timeline finding (its id, such as breach-3, from polaris order timeline --json) the report never names, or a
# ### Role breaches that says None while the timeline lists breaches.
# Each area holds "- " findings (indented lines continue one) or None.
set -u
file=${1:?usage: check-report.sh report.md timeline.json}
timeline=${2:?usage: check-report.sh report.md timeline.json (polaris order timeline --json saved to \$POLARIS_SCRATCH)}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
[ -f "$timeline" ] || {
	echo "check-report: timeline $timeline not found: polaris order timeline --order \"\$POLARIS_ORDER_ID\" --json > \"\$POLARIS_SCRATCH/timeline.json\"" >&2
	exit 2
}
ids=$(grep -oE '"id": *"(breach|verify|wait|run|stall|model)-[0-9]+"' "$timeline" | sed 's/.*"\([a-z]*-[0-9]*\)"$/\1/')
breaches=0
missing=""
for id in $ids; do
	case $id in breach-*) breaches=$((breaches + 1)) ;; esac
	grep -qw -- "$id" "$file" || missing="$missing $id"
done
bad=0
if [ -n "$missing" ]; then
	echo "check-report: $file: timeline findings not in the report:$missing; name each one: report it under its area, or dismiss it with the reason" >&2
	bad=1
fi
awk -v file="$file" -v breaches="$breaches" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
function finish() {
	if (finding != "" && (finding !~ /Evidence:/ || finding !~ /Fix:/))
		fail("\"### " area "\": a finding needs Evidence: (a timeline, log or session line) and Fix: (the change to Polaris): " substr(finding, 1, 80))
	finding = ""
}
BEGIN {
	n = split("Idle and waiting|Failures and restarts|Wasted work|Role breaches|Verification|Cost|Scope", want, "|")
	for (i = 1; i <= n; i++) known[want[i]] = 1
}
{ sub(/[ \t\r]+$/, "") }
/^## / {
	finish()
	inside = ($0 == "## Polaris")
	if (inside) polaris = 1
	area = ""
	next
}
inside && /^### / {
	finish()
	area = substr($0, 5)
	seen[area] = 1
	next
}
!inside || area == "" || !(area in known) { next }
/^- / { finish(); finding = $0; body[area] = 1; next }
/^[ \t]+[^ \t]/ { if (finding != "") finding = finding " " $0; next }
/^None\.$/ { finish(); body[area] = 1; none[area] = 1; next }
/^\|/ { finish(); body[area] = 1; next }
/[^[:space:]]/ { finish(); fail("\"### " area "\": not a finding; write each as - **<what>** ... Evidence: ... Fix: ..., or None.: " $0) }
END {
	finish()
	if (!polaris) {
		fail("no \"## Polaris\" section: reflect on how the run went, from polaris order timeline, the log and the reports")
		exit 1
	}
	for (i = 1; i <= n; i++) {
		if (!(want[i] in seen)) fail("\"## Polaris\" has no \"### " want[i] "\"")
		else if (!(want[i] in body)) fail("\"### " want[i] "\" is empty; write None. when nothing went wrong there")
	}
	if ("Cost" in none) fail("\"### Cost\" says None.: give each role'"'"'s model, time and cost from the timeline")
	if ("Role breaches" in none && breaches > 0)
		fail("\"### Role breaches\" says None. but the timeline lists " breaches " breach findings: report each, or dismiss it with the reason")
	exit bad
}' "$file" || bad=1
exit $bad
