#!/bin/sh
# comments.sh <base> [<head>]: lists each line holding a comment that the change from <base> adds (see lib.sh), as
# path:line: text, and exits 1 when there is any. A Swift file's header, the // block its first lines hold, is not
# a finding, nor are Go build directives or a shebang. With the empty tree as <base> and a commit as <head>, it
# lists every comment at that commit; the dashboard counts them so.
#
# It reads each file's whole text, so a comment marker inside a string is not a comment, even in a string that
# spans lines (Swift, Kotlin, Python and Dart triple quotes, Go raw strings, JavaScript template literals, shell and
# SQL quotes), and every line of a /* */ block is. # starts a comment only at the start of a line or after a space
# or tab. In shell, a backslash quotes the next character, $'...' is a string with backslash escapes, a here-string
# (<<<) is not a here-document, and a here-document body (<<WORD or <<-WORD, the word quoted or not, to its terminator
# line) is text. A Rust char literal ('"', '\'') is text. A URL in JSX text (scheme://address) and an unquoted CSS url(...)
# are not comments. In HTML, quotes count only inside a tag, and a tag starts with < followed by a letter, /, ! or ?.
# Known limits, read as code: JavaScript regular expression literals, a template literal nested inside ${...}, an
# apostrophe in JSX text, Swift raw strings (#"..."#), a here-document word that does not start with a letter or _,
# an arithmetic shift by a name ($((x << n))), and an apostrophe in an unquoted YAML value.
set -u
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$here/lib.sh"
start_audit comments "${1:?usage: comments.sh <base> [<head>]}" "${2:-}"

# syntax sets how a file writes comments and strings:
#   lang: slash (// and /* */), hash (#), css (/* */), html (<!-- -->), sql (-- and /* */) or none
#   sq: what ' opens: str (a string with \ escapes), lit (one without), chr (a one-character literal), or - (nothing)
#   bt: what ` opens: raw (a string across lines, no escapes), tpl (across lines, with escapes), or -
#   tq: the triple quotes that open a string across lines: dq ("""), both (""" and '''), or -
#   ml: 1 when ' and " strings may span lines (shell, SQL)
#   jsx: 1 when a URL can stand in markup text (TSX, JSX)
#   url: 1 when url(...) holds an unquoted URL (CSS, SCSS)
syntax() {
	lang=none sq=- bt=- tq=- ml=0 jsx=0 url=0
	case "$1" in
	*.swift) lang=slash tq=dq ;;
	*.kt | *.kts) lang=slash sq=str tq=dq ;;
	*.go) lang=slash sq=str bt=raw ;;
	*.tsx | *.jsx) lang=slash sq=str bt=tpl jsx=1 ;;
	*.ts | *.js | *.mjs | *.cjs) lang=slash sq=str bt=tpl ;;
	*.dart) lang=slash sq=str tq=both ;;
	*.rs) lang=slash sq=chr ;;
	*.scss) lang=slash sq=str url=1 ;;
	*.java | *.c | *.h | *.cc | *.cpp | *.hpp | *.m | *.mm | *.cs | *.proto) lang=slash sq=str ;;
	*.py) lang=hash sq=str tq=both ;;
	*.rb | *.pl) lang=hash sq=str ;;
	*.sh | *.bash | *.zsh) lang=hash sq=lit ml=1 ;;
	*.yml | *.yaml | *.toml | */Makefile | Makefile | */Dockerfile | Dockerfile) lang=hash sq=lit ;;
	*.css) lang=css sq=str url=1 ;;
	*.html | *.htm | *.xml | *.xhtml | *.svg | *.plist | *.storyboard | *.xib | *.vue | *.svelte) lang=html ;;
	*.sql) lang=sql sq=lit ml=1 ;;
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
	content "$new" "$path" | awk -v path="$path" -v lang="$lang" -v sq="$sq" -v bt="$bt" -v tq="$tq" -v ml="$ml" \
		-v jsx="$jsx" -v url="$url" -v ranges="$ranges" '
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
		# A here-document body is text, not code, up to its terminator line.
		if (state == "heredoc") {
			end = line
			if (hdash) sub(/^\t+/, "", end)
			if (end == hterm) state = "code"
			next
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
				if (c == "<" && substr(line, i + 1, 1) ~ /[A-Za-z\/!?]/) intag = 1
				else if (c == ">") intag = 0
				else if (intag && (c == "\"" || c == "\047")) open(c, 1, 0)
				i++
				continue
			}
			if (url && tolower(substr(line, i, 4)) == "url(" && substr(line, i + 4, 1) !~ /["\047]/) {
				open(")", 0, 0)
				i += 4
				continue
			}
			# A URL in JSX text: a scheme, ://, then more of the address.
			if (jsx && two == "//" && substr(line, 1, i - 1) ~ /[A-Za-z][A-Za-z0-9+.-]*:$/ && substr(line, i + 2, 1) ~ /[^ \t]/) { i += 2; continue }
			if (lang == "hash" && ml) {
				# Shell: a backslash quotes the next character, $'...' is a
				# string with backslash escapes, <<< is a here-string (its
				# word stays on the line), and <<WORD (or <<-WORD, the word
				# quoted or not) starts a here-document on the next line.
				if (c == "\\") { i += 2; continue }
				if (two == "$\047") { open("\047", ml, 1); i += 2; continue }
				if (three == "<<<") { i += 3; continue }
				if (two == "<<" &&
					match(substr(line, i + 2), /^-?[ \t]*["\047]?[A-Za-z_][A-Za-z0-9_]*["\047]?/)) {
					word = substr(line, i + 2, RLENGTH)
					hdash = substr(word, 1, 1) == "-"
					gsub(/^-?[ \t]*|["\047]/, "", word)
					hterm = word
					pending = 1
					i += 2 + RLENGTH
					continue
				}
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
			# A Rust char literal (a quote, one character or escape, a
			# quote) is text; a lifetime such as \047a has no closing quote.
			if (sq == "chr" && c == "\047" && match(substr(line, i), /^\047(\\\047|\\[^\047]+|[^\\\047])\047/)) {
				i += RLENGTH
				continue
			}
			if (c == "\"") open(c, ml, lang != "sql")
			else if (c == "\047" && (sq == "str" || sq == "lit")) open(c, ml, sq == "str")
			else if (c == "`" && bt != "-") open(c, 1, bt == "tpl")
			i++
		}
		if (state == "str" && !multi) state = "code"
		if (pending) {
			state = "heredoc"
			pending = 0
		}
		if (hit && (NR in want)) {
			sub(/^[[:space:]]+/, "", line)
			print path ":" NR ": " line
		}
	}'
done)

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
