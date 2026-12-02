package delivery

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/proof"
)

// MaxPRBodyBytes is the most a PR body may be. GitHub refuses a body over
// 65,536 characters; a byte count is never smaller than the character or
// UTF-16 count, so a body within it always fits.
const MaxPRBodyBytes = 60_000

// UploadLinkBytes is how long an upload link may be when a body is sized
// before its media are uploaded. GitHub's links
// (https://github.com/user-attachments/assets/<uuid>) are 79 bytes.
const UploadLinkBytes = 120

// maxFitRounds bounds how often the notes are cut again when a cut body
// is still over the limit, as the truncation lines it adds may make it.
const maxFitRounds = 8

// fitSlack is how many bytes past the excess each further round cuts.
const fitSlack = 256

// ErrPRBodyTooLong means the body passes MaxPRBodyBytes even with every
// note cut: the parts that are never cut (the summary, ticket, media,
// tests and perf tables) are too long on their own.
var ErrPRBodyTooLong = errors.New("PR body is over GitHub's limit")

// The note sections, docs and notes, hold markdown agents wrote, of any
// length; fitNotes cuts them to fit the body.

// boldLine matches a line that is all bold: a note's title.
var boldLine = regexp.MustCompile(`^\*\*[^\n]*\*\*$`)

// splitTitle splits a note into its bold first line, when it starts with
// one, and the rest.
func splitTitle(text string) (title, rest string) {
	text = strings.TrimSpace(text)
	first, after, _ := strings.Cut(text, "\n")
	if boldLine.MatchString(strings.TrimSpace(first)) {
		return strings.TrimSpace(first), strings.TrimSpace(after)
	}
	return "", text
}

// docsSection is what each current docs item says: one dot point per
// file it changed, with what changed, else its text without the title
// line, as the scribe wrote it: its dot points kept, its headings demoted
// (noteTexts), and a lone paragraph shown as it is. "No docs impact:
// <reason>" reads as the reason alone.
func (in PRBodyInput) docsSection(current []proof.ProofItem, texts map[string]string) string {
	var parts []string
	for _, item := range ofKind(current, proof.KindDocs) {
		if files := metaDocFiles(item.Meta); len(files) > 0 {
			var b strings.Builder
			for _, f := range files {
				if f.summary != "" {
					fmt.Fprintf(&b, "- `%s`: %s\n", code(f.path), in.linkSHAs(inline(Clean(f.summary))))
				} else {
					fmt.Fprintf(&b, "- `%s`\n", code(f.path))
				}
			}
			parts = append(parts, strings.TrimSpace(b.String()))
			continue
		}
		_, text := splitTitle(texts[item.ID])
		if text == "" {
			text = in.linkSHAs(inline(Clean(item.Caption)))
		}
		if text = withoutLabel(text, item.Title); text != "" {
			parts = append(parts, text)
		}
	}
	return section("Docs", strings.Join(parts, "\n\n"))
}

// withoutLabel drops a leading "<title>:" from text, such as "No docs
// impact: ", keeping what follows with a capital.
func withoutLabel(text, title string) string {
	text = strings.TrimSpace(text)
	for _, label := range []string{inline(title), "No docs impact"} {
		if label == "" || len(text) <= len(label) || !strings.EqualFold(text[:len(label)], label) {
			continue
		}
		rest := strings.TrimLeft(text[len(label):], " ")
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		rest = strings.TrimSpace(rest[1:])
		if rest != "" {
			return strings.ToUpper(rest[:1]) + rest[1:]
		}
	}
	return text
}

// notesSection shows each current quality note: a bold one-line title, its
// own when it starts with one, then its points.
func notesSection(current []proof.ProofItem, texts map[string]string) string {
	var parts []string
	for _, item := range ofKind(current, proof.KindQuality) {
		if proof.IsSummary(item) {
			continue
		}
		title, text := splitTitle(texts[item.ID])
		if title == "" {
			title = bold(itemTitle(item))
		}
		parts = append(parts, strings.TrimSpace(title+"\n\n"+text))
	}
	return section("Notes", strings.Join(parts, "\n\n"))
}

// noteTexts prepares the notes' markdown for the body: plain ASCII, so
// what fitNotes cuts is what the body holds, internal wording removed,
// headings demoted to bold lines, and the fences and <details> a note
// leaves open closed, so nothing after it falls inside one. Commit SHAs
// in them are linked (see linkSHAs).
func (in PRBodyInput) noteTexts() map[string]string {
	out := maps.Clone(in.Texts)
	if out == nil {
		out = map[string]string{}
	}
	for id, text := range out {
		text = in.linkSHAs(DemoteHeadings(Clean(ASCII(strings.TrimSpace(text)))))
		out[id] = strings.TrimRight(text, "\n") + closers(text)
	}
	return out
}

// shownNote is a note the body shows as text: a quality item, or a docs
// item without a file list. text is its whole text.
type shownNote struct {
	id, text string
}

// shownNotes lists the current notes whose text the body shows.
func shownNotes(current []proof.ProofItem, texts map[string]string) []shownNote {
	var notes []shownNote
	for _, item := range current {
		// The summary is never cut, as the rest of the Summary section isn't.
		shown := (item.Kind == proof.KindQuality && !proof.IsSummary(item)) || (item.Kind == proof.KindDocs && len(metaDocFiles(item.Meta)) == 0)
		if text := texts[item.ID]; shown && strings.TrimSpace(text) != "" {
			notes = append(notes, shownNote{id: item.ID, text: text})
		}
	}
	return notes
}

// fitNotes cuts the notes by over bytes in all, sharing what is left
// fairly: notes are given equal shares, a note within its share keeps all
// of it, and what it leaves goes to the longer ones, so a short verdict is
// never cut while a long listing survives. A note over its share keeps its
// head and ends with a line saying it was cut. Each round cuts from the
// whole texts again. It reports false when no note can give up more.
func fitNotes(texts map[string]string, notes []shownNote, over int) bool {
	shown := 0
	for _, n := range notes {
		shown += len(texts[n.id])
	}
	left := shown - over
	order := make([]shownNote, len(notes))
	copy(order, notes)
	sort.SliceStable(order, func(i, j int) bool { return len(order[i].text) < len(order[j].text) })
	after := 0
	for i, n := range order {
		share := max(0, left/(len(order)-i))
		texts[n.id] = cutNote(n.text, share)
		left -= len(texts[n.id])
		after += len(texts[n.id])
	}
	return after < shown
}

// cutNote cuts text, a note, to share bytes when it is longer: its head,
// cut at the share (at the last newline only when that keeps most of it,
// else at a character), the fences and <details> it leaves open closed,
// then a line saying how many characters were cut. A share too small for
// the line keeps the line alone.
func cutNote(text string, share int) string {
	if len(text) <= share {
		return text
	}
	notice := func(cut int) string {
		return fmt.Sprintf("\n\n_%s characters of this note were cut to fit GitHub's limit._", thousands(cut))
	}
	budget := share - len(notice(utf8.RuneCountInString(text)))
	var out string
	for range 4 {
		at := cutPoint(text, budget)
		head := text[:at]
		out = strings.TrimRight(head+closers(head), "\n") + notice(utf8.RuneCountInString(text[at:]))
		if len(out) <= share || at == 0 {
			break
		}
		budget -= len(out) - share
	}
	return strings.TrimLeft(out, "\n")
}

// cutPoint is where to cut text to keep at most budget bytes: at the last
// newline when that keeps at least three quarters of the budget, else at
// the budget, moved back to the start of a character.
func cutPoint(text string, budget int) int {
	if budget <= 0 {
		return 0
	}
	at := min(budget, len(text))
	if nl := strings.LastIndexByte(text[:at], '\n'); nl >= 0 && nl+1 >= at*3/4 {
		return nl + 1
	}
	for at > 0 && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}

// closers is the markdown that closes what text leaves open: a fenced code
// block (backticks or tildes, of any length; only a run of the same
// character at least as long closes it) and <details> elements.
func closers(text string) string {
	fence, details := "", 0
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indented := len(line)-len(trimmed) > 3
		if fence != "" {
			if !indented && closesFence(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if run := fenceRun(trimmed); run != "" && !indented {
			fence = run
			continue
		}
		// Inline code spans mention tags without opening them.
		lower := strings.ToLower(inlineCode.ReplaceAllString(line, ""))
		details = max(0, details+strings.Count(lower, "<details")-strings.Count(lower, "</details>"))
	}
	var b strings.Builder
	if fence != "" {
		b.WriteString("\n" + fence)
	}
	for range details {
		b.WriteString("\n</details>")
	}
	return b.String()
}

// inlineCode matches an inline code span.
var inlineCode = regexp.MustCompile("`[^`]*`")

// fenceRun is the run of three or more backticks or tildes that opens a
// fenced code block at the start of line, or "".
func fenceRun(line string) string {
	if line == "" || (line[0] != '`' && line[0] != '~') {
		return ""
	}
	n := len(line) - len(strings.TrimLeft(line, line[:1]))
	if n < 3 {
		return ""
	}
	return line[:n]
}

// closesFence reports whether line closes the fenced block fence opened: a
// run of the same character at least as long, and nothing else.
func closesFence(line, fence string) bool {
	run := fenceRun(line)
	return run != "" && run[0] == fence[0] && len(run) >= len(fence) && strings.TrimSpace(line[len(run):]) == ""
}

// thousands formats n with comma separators: 109412 is "109,412".
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type docFile struct{ path, summary string }

func metaDocFiles(meta map[string]any) []docFile {
	raw, _ := meta["files"].([]any)
	out := make([]docFile, 0, len(raw))
	for _, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if path := metaString(m, "path"); path != "" {
			out = append(out, docFile{path: path, summary: metaString(m, "summary")})
		}
	}
	return out
}
