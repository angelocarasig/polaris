#!/bin/sh
# comments.sh <base>: lists each line holding a comment that the change from <base> adds (see lib.sh), as
# path:line: text, and exits 1 when there is any. A Swift file's header, the // block its first lines hold, is not
# a finding, nor are Go build directives or a shebang.
#
# It reads each file's whole text, so a comment marker inside a string is not a comment, even in a string that
# spans lines (Swift, Kotlin, Python and Dart triple quotes, Go raw strings, JavaScript template literals), and every
# line of a /* */ block is. # starts a comment only at the start of a line or after a space or tab.
# Known limits, read as code: JavaScript regular expression literals, a template literal nested inside ${...},
# Swift raw strings (#"..."#), shell here-documents, and an apostrophe in an unquoted YAML value.
set -u
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$here/lib.sh"
start_audit comments "${1:?usage: comments.sh <base>}"

# syntax sets how a file writes comments and strings:
#   lang: slash (// and /* */), hash (#), css (/* */), html (<!-- -->), sql (-- and /* */) or none
#   sq: what ' opens: str (a string with \ escapes), lit (one without), or - (nothing)
#   bt: what ` opens: raw (a string across lines, no escapes), tpl (across lines, with escapes), or -
#   tq: the triple quotes that open a string across lines: dq ("""), both (""" and '''), or -
syntax() {
	lang=none sq=- bt=- tq=-
	case "$1" in
	*.swift) lang=slash tq=dq ;;
	*.kt | *.kts) lang=slash sq=str tq=dq ;;
	*.go) lang=slash sq=str bt=raw ;;
	*.ts | *.tsx | *.js | *.jsx | *.mjs | *.cjs) lang=slash sq=str bt=tpl ;;
	*.dart) lang=slash sq=str tq=both ;;
	*.rs) lang=slash ;;
	*.java | *.c | *.h | *.cc | *.cpp | *.hpp | *.m | *.mm | *.cs | *.scss | *.proto) lang=slash sq=str ;;
	*.py) lang=hash sq=str tq=both ;;
	*.rb | *.pl) lang=hash sq=str ;;
	*.sh | *.bash | *.zsh | *.yml | *.yaml | *.toml | */Makefile | Makefile | */Dockerfile | Dockerfile) lang=hash sq=lit ;;
	*.css) lang=css sq=str ;;
	*.html | *.htm | *.xml | *.xhtml | *.svg | *.plist | *.storyboard | *.xib | *.vue | *.svelte) lang=html ;;
	*.sql) lang=sql sq=lit ;;
	esac
}

findings=$(changed | while IFS=' ' read -r new path; do
	syntax "$path"
	[ "$lang" = none ] && continue
	# The added lines, as start:count ranges from the diff's hunk headers.
	ranges=$(added "$new" "$path" | awk '/^@@/ {
		match($0, /\+[0-9]+(,[0-9]+)?/)
		n = split(substr($0, RSTART + 1, RLENGTH - 1), p, ",")
		count = n == 2 ? p[2] : 1
		if (count > 0) printf "%s:%s ", p[1], count
	}')
	[ -n "$ranges" ] || continue
	content "$new" "$path" | awk -v path="$path" -v lang="$lang" -v sq="$sq" -v bt="$bt" -v tq="$tq" -v ranges="$ranges" '
	function open(d, m, e) { state = "str"; delim = d; multi = m; esc = e }
	BEGIN {
		n = split(ranges, r, " ")
		for (k = 1; k <= n; k++) {
			split(r[k], p, ":")
			for (j = 0; j < p[2]; j++) want[p[1] + j] = 1
		}
		state = "code"
		inheader = path ~ /\.swift$/
	}
	{
		line = $0
		if (inheader) {
			if (line ~ /^[[:space:]]*\/\//) next
			inheader = 0
		}
		hit = (state == "block" || state == "markup") && line ~ /[^[:space:]]/
		first = match(line, /[^[:space:]]/) ? RSTART : 0
		len = length(line)
		i = 1
		while (i <= len) {
			c = substr(line, i, 1)
			two = substr(line, i, 2)
			three = substr(line, i, 3)
			if (state == "block") {
				if (two == "*/") { state = "code"; i += 2 } else i++
				continue
			}
			if (state == "markup") {
				if (three == "-->") { state = "code"; i += 3 } else i++
				continue
			}
			if (state == "str") {
				if (esc && c == "\\") { i += 2; continue }
				if (substr(line, i, length(delim)) == delim) { state = "code"; i += length(delim) } else i++
				continue
			}
			if (lang == "html") {
				if (substr(line, i, 4) == "<!--") { hit = 1; state = "markup"; i += 4; continue }
				if (c == "<") intag = 1
				else if (c == ">") intag = 0
				else if (intag && (c == "\"" || c == "\047")) open(c, 1, 0)
				i++
				continue
			}
			if (lang == "slash" && two == "//") {
				rest = substr(line, i)
				if (!(i == first && (rest ~ /^\/\/go:/ || rest ~ /^\/\/ \+build/))) hit = 1
				break
			}
			if (lang == "hash" && c == "#" && (i == 1 || substr(line, i - 1, 1) ~ /[ \t]/)) {
				if (!(NR == 1 && two == "#!")) hit = 1
				break
			}
			if (lang == "sql" && two == "--") { hit = 1; break }
			if ((lang == "slash" || lang == "css" || lang == "sql") && two == "/*") { hit = 1; state = "block"; i += 2; continue }
			if ((tq == "dq" || tq == "both") && three == "\"\"\"") { open(three, 1, 1); i += 3; continue }
			if (tq == "both" && three == "\047\047\047") { open(three, 1, 1); i += 3; continue }
			if (c == "\"") open(c, 0, lang != "sql")
			else if (c == "\047" && sq != "-") open(c, 0, sq == "str")
			else if (c == "`" && bt != "-") open(c, 1, bt == "tpl")
			i++
		}
		if (state == "str" && !multi) state = "code"
		if (hit && (NR in want)) {
			sub(/^[[:space:]]+/, "", line)
			print path ":" NR ": " line
		}
	}'
done)

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
