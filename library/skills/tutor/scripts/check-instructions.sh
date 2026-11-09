#!/bin/sh
# check-instructions.sh instructions.md: fails naming each line that hands the student code instead of a
# description: a fenced block other than ```sh, a command that copies, moves or patches files in or writes a
# source file, a source file under an agent's folder, a /tmp path, a simulator UDID or a lease id. Fails too when
# no step runs the order's verify.sh.
set -u
file=${1:?usage: check-instructions.sh instructions.md}
[ -f "$file" ] || {
	echo "check-instructions: $file not found" >&2
	exit 2
}
awk -v file="$file" '
function fail(msg) { printf "check-instructions: %s:%d: %s\n", file, NR, msg > "/dev/stderr"; bad = 1 }
BEGIN {
	src = "\\.(swift|go|ts|tsx|js|jsx|py|kt|java|m|mm|h|c|cc|cpp|rs|rb)([^A-Za-z0-9_]|$)"
	hex = "[0-9A-Fa-f]"
	udid = hex hex hex hex hex hex hex hex "-" hex hex hex hex "-" hex hex hex hex "-" hex hex hex hex "-"
}
/^[ \t]*```/ {
	if (!fenced) {
		fenced = 1
		info = $0
		sub(/^[ \t]*```[ \t]*/, "", info)
		sub(/[ \t].*$/, "", info)
		shell = (info == "sh")
		if (!shell) fail("a ```" info " block: instructions hold no code. Describe the change (file, symbol, behaviour) and name the example to copy by path; only ```sh blocks, for commands")
	} else {
		fenced = 0
	}
	next
}
/verify\.sh/ { verify = 1 }
index($0, "/tmp/") { fail("a /tmp path: logs and temp files go in \"$POLARIS_SCRATCH\", which is the student'"'"'s own") }
$0 ~ udid { fail("a simulator UDID: the student leases its own with polaris sim acquire --wait") }
/lease_id|sim release [^ ]/ { fail("a lease id: the student leases its own simulator and releases it with polaris sim release") }
$0 ~ ("/agents/[^[:space:]]*" src) { fail("a source file in an agent'"'"'s folder: the student writes the code; nothing is copied in") }
fenced && shell {
	if ($0 ~ /(^|[;&|(`[:space:]])(cp|mv|install|rsync|ditto|patch)[[:space:]]/ || $0 ~ /git (apply|am|checkout [^ ]+ --)[[:space:]]/ || $0 ~ /<</)
		fail("a command that copies, moves or patches files in: the student writes each change itself: " $0)
	else if ($0 ~ ("(>|tee)[[:space:]]*[^[:space:]&]*" src))
		fail("a command that writes a source file: the student writes each change itself: " $0)
}
END {
	if (fenced) fail("a fenced block is never closed")
	if (!verify) { NR = 0; fail("no step runs the order'"'"'s verify.sh") }
	exit bad
}' "$file"
