#!/bin/sh
# check-report.sh report.md: fails naming each way the pilot's report breaks its shape: the Build, Environment,
# Baseline, Proof and Findings sections in order and not empty, a commit in Build and Baseline, the counts line,
# the New group before the Pre-existing group, each finding a "- **<id>** <high|medium|low>: <what>" bullet,
# each group sorted by severity, counts that match the bullets, and no id used twice.
set -u
file=${1:?usage: check-report.sh report.md}
[ -f "$file" ] || {
	echo "check-report: $file not found" >&2
	exit 2
}
awk -v file="$file" '
function fail(msg) { printf "check-report: %s: %s\n", file, msg > "/dev/stderr"; bad = 1 }
function sha(w) { return length(w) >= 7 && length(w) <= 40 && w ~ /^[0-9A-Fa-f]+$/ }
# hascommit: a SHA in context, a code span holding only one, or one right after "commit", "base" or "sha".
function hascommit(s,   t, n, i, w) {
	t = s
	while (match(t, /`[^`]*`/)) {
		if (sha(substr(t, RSTART + 1, RLENGTH - 2))) return 1
		t = substr(t, RSTART + RLENGTH)
	}
	n = split(s, w, /[ \t(),.;:]+/)
	for (i = 2; i <= n; i++) {
		if (tolower(w[i - 1]) ~ /^(commit|base|sha)$/ && sha(w[i])) return 1
	}
	return 0
}
BEGIN {
	n = split("Build|Environment|Baseline|Proof|Findings", want, "|")
	for (i = 1; i <= n; i++) rank[want[i]] = i
	sev["high"] = 1; sev["medium"] = 2; sev["low"] = 3
}
{ sub(/[ \t\r]+$/, "") }
/^## / {
	current = substr($0, 4)
	group = ""
	seen[current] = 1
	if (current in rank) order[++found] = current
	next
}
/[^[:space:]]/ && current != "" { body[current] = 1 }
current == "Build" && hascommit($0) { commit["Build"] = 1 }
current == "Baseline" && hascommit($0) { commit["Baseline"] = 1 }
current != "Findings" || !/[^[:space:]]/ { next }
/^### / {
	group = substr($0, 5)
	if (group != "New" && group != "Pre-existing") { fail("unknown group \"### " group "\"; use \"### New\" and \"### Pre-existing\""); group = "?"; next }
	groups[group] = ++ngroups
	last[group] = 0
	next
}
group == "" {
	if (counted) { fail("text before \"### New\": " $0); next }
	if ($0 !~ /^New: [0-9]+ \([0-9]+ high, [0-9]+ medium, [0-9]+ low\)\. Pre-existing: [0-9]+ \([0-9]+ high, [0-9]+ medium, [0-9]+ low\)\.$/) {
		fail("no counts line: want \"New: N (H high, M medium, L low). Pre-existing: N (H high, M medium, L low).\", got: " $0)
		counted = 1
		next
	}
	counted = 1
	line = $0
	gsub(/[^0-9]+/, " ", line)
	split(line, c, " ")
	said["New"] = c[1]; said["New", "high"] = c[2]; said["New", "medium"] = c[3]; said["New", "low"] = c[4]
	said["Pre-existing"] = c[5]; said["Pre-existing", "high"] = c[6]; said["Pre-existing", "medium"] = c[7]; said["Pre-existing", "low"] = c[8]
	countsline = $0
	next
}
group == "?" { next }
$0 == "None." || /^[ \t]/ { next }
{
	if ($0 !~ /^- \*\*[^*]+\*\* (high|medium|low): ./) { fail("\"### " group "\": not a finding (- **<id>** <high|medium|low>: <what>): " $0); next }
	id = $0; sub(/^- \*\*/, "", id); sub(/\*\*.*/, "", id)
	s = $0; sub(/^- \*\*[^*]+\*\* /, "", s); sub(/:.*/, "", s)
	if (id in ids) fail("finding id \"" id "\" used twice")
	ids[id] = 1
	if (sev[s] < last[group]) fail("\"### " group "\" is not sorted by severity: " id " (" s ") comes after a less severe finding")
	last[group] = sev[s]
	got[group]++
	got[group, s]++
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
	if ("Build" in seen && !("Build" in commit)) fail("\"## Build\" names no commit: give the SHA you built")
	if ("Baseline" in seen && !("Baseline" in commit)) fail("\"## Baseline\" names no commit: give the SHA you compared with")
	if ("Findings" in seen) {
		if (!counted) fail("no counts line in \"## Findings\"")
		for (g = 1; g <= 2; g++) {
			name = g == 1 ? "New" : "Pre-existing"
			if (!(name in groups)) fail("no \"### " name "\" group; write None. under it when it has no findings")
		}
		if (("New" in groups) && ("Pre-existing" in groups) && groups["Pre-existing"] < groups["New"])
			fail("\"### Pre-existing\" comes before \"### New\"")
		if (countsline != "") {
			for (g = 1; g <= 2; g++) {
				name = g == 1 ? "New" : "Pre-existing"
				if (said[name] + 0 != got[name] + 0 || said[name, "high"] + 0 != got[name, "high"] + 0 ||
					said[name, "medium"] + 0 != got[name, "medium"] + 0 || said[name, "low"] + 0 != got[name, "low"] + 0)
					fail("counts say " name ": " said[name] " (" said[name, "high"] " high, " said[name, "medium"] " medium, " said[name, "low"] " low), but the list has " \
						got[name] + 0 " (" got[name, "high"] + 0 " high, " got[name, "medium"] + 0 " medium, " got[name, "low"] + 0 " low)")
			}
		}
	}
	exit bad
}' "$file"
