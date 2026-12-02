package delivery

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/angelocarasig/polaris/proof"
)

// The PR body is written for a reader of the repository, not of the order:
// plain ASCII, no Polaris-internal names, rounded numbers, and every commit a
// link GitHub can open.

// asciiRunes maps the non-ASCII characters agents and Polaris tend to write
// to plain words or punctuation. Code points, so this file stays ASCII.
var asciiRunes = map[rune]string{
	0x00b7: "-", // middle dot
	0x2022: "-", // bullet
	0x2013: "-", // en dash
	0x2014: "-", // em dash
	0x2212: "-", // minus sign
	0x2192: " to ",
	0x21d2: " to ",
	0x2190: " from ",
	0x2194: " and ",
	0x2713: "Pass", // check mark
	0x2714: "Pass",
	0x2717: "Fail", // ballot x
	0x2718: "Fail",
	0xfe0f: "", // emoji presentation selector
	0x200b: "", // zero-width space
	0x2026: "...",
	0x2018: "'", 0x2019: "'", 0x201a: "'",
	0x201c: `"`, 0x201d: `"`, 0x201e: `"`,
	0x00a0: " ", 0x2009: " ", 0x202f: " ",
	0x00d7: "x",
	0x2264: "<=", 0x2265: ">=", 0x2260: "!=", 0x00b1: "+/-", 0x2248: "about ",
	0x00b5: "u", 0x03bc: "u",
	0x00b0: " degrees",
}

// ASCII makes s plain ASCII: known symbols become words or punctuation,
// accented letters lose their accents, and anything else is dropped.
func ASCII(s string) string {
	if IsASCII(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		if word, ok := asciiRunes[r]; ok {
			b.WriteString(word)
			continue
		}
		for _, part := range norm.NFD.String(string(r)) {
			if part < 0x80 && !unicode.Is(unicode.Mn, part) {
				b.WriteRune(part)
			}
		}
	}
	// An arrow written with spaces around it keeps one on each side.
	return spacedWord.ReplaceAllStringFunc(b.String(), func(m string) string {
		return " " + strings.TrimSpace(m) + " "
	})
}

// spacedWord matches a word an arrow became, with the spaces it was
// written with doubled.
var spacedWord = regexp.MustCompile(` {2}(?:to|from|and) {1,2}| (?:to|from|and) {2}`)

// IsASCII reports whether s has only ASCII bytes.
func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// internalWording matches what only makes sense inside Polaris: agent
// names, work-unit ids, review and fix rounds, finding ids, and paths into
// Polaris's own folders and agent instruction files.
var internalWording = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:gatherer|gather|designer|design-reviewer|teacher|tutor|student|learner|auditor|audit|reviewer|code-reviewer|pilot|tester|profiler|scribe|chronicler|driver|resolver)-(?:wu)?\d+(?:'s)?\b`),
	regexp.MustCompile(`(?i)\bWU-?\d+(?:'s)?\b`),
	regexp.MustCompile(`(?i)\b(?:(?:fix|review|rework)\s+)?round\s+\d+\b`),
	regexp.MustCompile(`\b(?:a11y|pilot|audit|review|design|code):[A-Za-z0-9._#-]+(?::[A-Za-z0-9._#-]+)*`),
	regexp.MustCompile("`?[^\\s`()]*\\.polaris/[^\\s`()]*`?"),
	regexp.MustCompile("`?\\b(?:CLAUDE|AGENTS)\\.md\\b`?"),
}

// leftovers tidies what removing internal wording leaves behind.
var leftovers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)\(\s*(?:see|in|at|from|by)?\s*[,;:]?\s*\)`), ""},
	{regexp.MustCompile(`\[\s*\]`), ""},
	{regexp.MustCompile(`[ \t]{2,}`), " "},
	{regexp.MustCompile(` +([,.;:)])`), "$1"},
	{regexp.MustCompile(`\( +`), "("},
	{regexp.MustCompile(`([,;:]){2,}`), "$1"},
}

// longDecimal matches a number with float noise or more precision than a
// reader needs, such as 532.8499999999999.
var longDecimal = regexp.MustCompile(`\b\d+\.\d{3,}\b`)

// Clean rewrites text an agent wrote for the PR body: internal wording is
// removed, long decimals are rounded, and the rest is left as written.
// Lines keep their indentation, so lists and code stay as they were.
func Clean(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		indent := line[:len(line)-len(trimmed)]
		changed := trimmed
		for _, re := range internalWording {
			changed = re.ReplaceAllString(changed, "")
		}
		changed = longDecimal.ReplaceAllStringFunc(changed, func(s string) string {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return s
			}
			return Round(f)
		})
		if changed != trimmed {
			for _, fix := range leftovers {
				changed = fix.re.ReplaceAllString(changed, fix.with)
			}
			changed = strings.TrimSpace(changed)
		}
		lines[i] = indent + changed
	}
	return strings.Join(lines, "\n")
}

// Round formats f for a reader: whole numbers from 100 up, one decimal
// place from 10, two below that, without trailing zeros.
func Round(f float64) string {
	places := 2
	switch a := math.Abs(f); {
	case a >= 100:
		places = 0
	case a >= 10:
		places = 1
	}
	s := strconv.FormatFloat(f, 'f', places, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		s = "0"
	}
	return s
}

// headingLine matches an ATX heading.
var headingLine = regexp.MustCompile(`^ {0,3}#{1,6}(?:\s+(.*?))?\s*#*\s*$`)

// setextUnderline matches the line under a setext heading.
var setextUnderline = regexp.MustCompile(`^ {0,3}(?:=+|-{2,})\s*$`)

// DemoteHeadings turns every heading in markdown into a bold line, so
// nothing in a note renders larger than the section it sits in. The bold
// line stands in a paragraph of its own, so it never joins a list above or
// below it. Fenced code is left alone.
func DemoteHeadings(markdown string) string {
	lines := strings.Split(markdown, "\n")
	fence := ""
	out := make([]string, 0, len(lines))
	apart := false // the last line out is a demoted heading
	add := func(line string) {
		if apart && strings.TrimSpace(line) != "" {
			out = append(out, "")
		}
		apart = false
		out = append(out, line)
	}
	demote := func(text string) {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, bold(text))
		apart = true
	}
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if closesFence(trimmed, fence) {
				fence = ""
			}
			add(line)
			continue
		}
		if run := fenceRun(trimmed); run != "" {
			fence = run
			add(line)
			continue
		}
		if m := headingLine.FindStringSubmatch(line); m != nil {
			if text := strings.TrimSpace(m[1]); text != "" {
				demote(text)
			}
			continue
		}
		prev := ""
		if i > 0 {
			prev = strings.TrimSpace(lines[i-1])
		}
		if setextUnderline.MatchString(line) && prev != "" && len(out) > 0 && !isListItem(prev) && !apart {
			out = out[:len(out)-1]
			demote(prev)
			continue
		}
		add(line)
	}
	return strings.Join(out, "\n")
}

func isListItem(line string) bool {
	return strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ")
}

// bold is text as one bold line, without emphasis it already had.
func bold(text string) string {
	text = strings.Trim(strings.TrimSpace(text), "*_")
	return "**" + escapeEmphasis(strings.TrimSpace(text)) + "**"
}

func escapeEmphasis(s string) string {
	return strings.ReplaceAll(s, "*", "\\*")
}

// htmlText makes one line of agent text safe inside an HTML table cell,
// where markdown does not render: it is escaped, and code spans and bold
// become their HTML tags.
func htmlText(s string) string {
	s = inline(s)
	if strings.Count(s, "`")%2 == 1 {
		// An unclosed span is plain text.
		return textEscaper.Replace(s)
	}
	var b strings.Builder
	for i, part := range strings.Split(s, "`") {
		if i%2 == 1 {
			b.WriteString("<code>" + textEscaper.Replace(part) + "</code>")
			continue
		}
		escaped := textEscaper.Replace(part)
		for strings.Count(escaped, "**") >= 2 {
			escaped = strings.Replace(escaped, "**", "<b>", 1)
			escaped = strings.Replace(escaped, "**", "</b>", 1)
		}
		b.WriteString(escaped)
	}
	return b.String()
}

// textEscaper escapes what HTML text cannot hold as itself; quotes and
// apostrophes read as they are.
var textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// attrEscaper escapes a double-quoted attribute value.
var attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// attr makes s safe as an HTML attribute value.
func attr(s string) string {
	return attrEscaper.Replace(inline(s))
}

// Badge colours, as GitHub uses them.
const (
	colorGreen = "2ea043"
	colorRed   = "cf222e"
	colorGrey  = "6e7781"
	colorBlue  = "0969da"
	colorAmber = "d29922"
)

// badge is a shields.io static badge as an HTML image: GitHub strips
// inline colour styles, so a badge is how a cell gets colour.
func badge(label, color, alt string) string {
	return fmt.Sprintf(`<img src="%s" alt="%s">`, badgeURL(label, color), attr(alt))
}

// badgeURL is a shields.io static badge with one message: its dashes and
// underscores doubled, as shields.io reads single ones as separators.
func badgeURL(label, color string) string {
	label = strings.NewReplacer("-", "--", "_", "__").Replace(label)
	return "https://img.shields.io/badge/" + strings.ReplaceAll(url.PathEscape(label), "+", "%2B") + "-" + color
}

// Commit is how a SHA proof names relates to the PR: a commit in it, or
// one on the base branch.
type Commit struct {
	// SHA is the full commit SHA links point at.
	SHA string
	// InPR is true for a commit the PR holds, false for one on its base.
	InPR bool
}

// commitLink is a SHA's short form and the GitHub URL that opens it, or
// ok false for a SHA that is neither in the PR nor on its base: such a SHA
// is never shown.
func (in PRBodyInput) commitLink(sha string) (short, link string, ok bool) {
	c, found := in.commit(sha)
	repo := strings.TrimSpace(in.Repo)
	if !found || repo == "" {
		return "", "", false
	}
	short = shortSHA(c.SHA)
	if c.InPR {
		if in.PRNumber <= 0 {
			return "", "", false
		}
		return short, fmt.Sprintf("https://github.com/%s/pull/%d/commits/%s", repo, in.PRNumber, c.SHA), true
	}
	return short, fmt.Sprintf("https://github.com/%s/commit/%s", repo, c.SHA), true
}

// commit finds sha in in.Commits, by itself or by a prefix shared with a
// key or a full SHA. Keys are tried in sorted order, so the result is the
// same every time.
func (in PRBodyInput) commit(sha string) (Commit, bool) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) < shortSHALen {
		return Commit{}, false
	}
	if c, ok := in.Commits[sha]; ok && c.SHA != "" {
		return c, true
	}
	keys := make([]string, 0, len(in.Commits))
	for key := range in.Commits {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		c := in.Commits[key]
		if c.SHA != "" && len(key) >= shortSHALen && (strings.HasPrefix(c.SHA, sha) || strings.HasPrefix(key, sha) || strings.HasPrefix(sha, key)) {
			return c, true
		}
	}
	return Commit{}, false
}

// commitRef is a commit as a trailing markdown parenthetical,
// " ([`abc1234`](url))", or "" when it cannot be linked.
func (in PRBodyInput) commitRef(sha string) string {
	if link := in.commitMarkdown(sha); link != "" {
		return " (" + link + ")"
	}
	return ""
}

// commitMarkdown is a commit as a markdown link, [`abc1234`](url).
func (in PRBodyInput) commitMarkdown(sha string) string {
	short, link, ok := in.commitLink(sha)
	if !ok {
		return ""
	}
	return fmt.Sprintf("[`%s`](%s)", short, link)
}

// commitHTML is a commit as an HTML link, for a table cell.
func (in PRBodyInput) commitHTML(sha string) string {
	short, link, ok := in.commitLink(sha)
	if !ok {
		return ""
	}
	return fmt.Sprintf(`<a href="%s"><code>%s</code></a>`, link, short)
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > shortSHALen {
		return sha[:shortSHALen]
	}
	return sha
}

// Commit SHAs in agent text. A token is a commit SHA when it is 7 to 40
// lowercase hex digits, at least one a digit, standing alone or alone in a
// code span. What a link, URL, tag or fenced block holds is never touched.
var (
	shaToken = `\b[0-9a-f]{7,40}\b`
	// markdownSHAs matches, in order of precedence, what markdown text
	// keeps as it is (fenced blocks, links, <a> elements, tags, URLs), a
	// code span, and a bare token.
	markdownSHAs = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~|\\[[^\\]\\n]*\\]\\([^)\\n]*\\)|<a\\b.*?</a>|<[^>\\n]*>|https?://[^\\s)<>\\]]+|`[^`\\n]*`|" + shaToken)
	// htmlSHAs is the same for escaped HTML text, where a code span is a
	// <code> element.
	htmlSHAs = regexp.MustCompile(`(?s)<a\b.*?</a>|<code>[^<]*</code>|<[^>]*>|https?://[^\s<>"]+|` + shaToken)
	wholeSHA = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// shaIn is the SHA a matched token holds, bare or alone in a code span,
// or "".
func shaIn(match string) string {
	inner := match
	switch {
	case strings.HasPrefix(match, "<code>"):
		inner = strings.TrimSuffix(strings.TrimPrefix(match, "<code>"), "</code>")
	case strings.HasPrefix(match, "`"):
		inner = strings.Trim(match, "`")
	}
	if wholeSHA.MatchString(inner) && strings.ContainsAny(inner, "0123456789") {
		return inner
	}
	return ""
}

// linkSHAs links each commit SHA in markdown text to the commit it names
// in the PR or on its base (see commitLink), as [`abc1234`](url). A SHA
// that names neither stays as written.
func (in PRBodyInput) linkSHAs(text string) string {
	return markdownSHAs.ReplaceAllStringFunc(text, func(m string) string {
		if link := in.commitMarkdown(shaIn(m)); link != "" {
			return link
		}
		return m
	})
}

// linkSHAsHTML is linkSHAs for escaped HTML text, as htmlText makes it.
func (in PRBodyInput) linkSHAsHTML(text string) string {
	return htmlSHAs.ReplaceAllStringFunc(text, func(m string) string {
		if link := in.commitHTML(shaIn(m)); link != "" {
			return link
		}
		return m
	})
}

// cellText is one line of agent text for an HTML table cell, its commit
// SHAs linked.
func (in PRBodyInput) cellText(s string) string {
	return in.linkSHAsHTML(htmlText(s))
}

// textSHAs lists the SHA-looking tokens in the text the body shows: the
// notes' and docs' texts, and the current items' titles, captions and
// notes.
func textSHAs(manifest proof.Manifest, starts proof.StageStarts, texts map[string]string) []string {
	var out []string
	scan := func(text string) {
		for _, m := range markdownSHAs.FindAllString(text, -1) {
			if sha := shaIn(m); sha != "" {
				out = append(out, sha)
			}
		}
	}
	for _, item := range currentItems(manifest.Items, starts) {
		scan(item.Title)
		scan(item.Caption)
		scan(metaString(item.Meta, "note"))
		scan(texts[item.ID])
	}
	return out
}
