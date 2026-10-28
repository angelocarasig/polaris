package delivery

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/proof"
)

// MaxPRBodyBytes is the most a PR body may be once GitHub stores it, its
// attachment links rewritten to upload URLs. GitHub refuses a body over
// 65,536 characters; a byte count is never smaller than the character or
// UTF-16 count, so a body within it always fits.
const MaxPRBodyBytes = 60_000

// UploadLinkBytes is how long the renderer allows an attachment's upload
// link to be. gh replaces each attachment's file name in the body with its
// upload URL (https://github.com/user-attachments/assets/<uuid>, 79
// bytes), so the body grows by this less the name.
const UploadLinkBytes = 120

// maxFitRounds bounds how often the notes are cut again when a cut body
// is still over the limit, as the truncation lines it adds may make it.
const maxFitRounds = 8

// ErrPRBodyTooLong means the body passes MaxPRBodyBytes even with every
// note cut: the parts that are never cut (the summary, tests and perf
// tables, attachments) are too long on their own.
var ErrPRBodyTooLong = errors.New("PR body is over GitHub's limit")

// The note sections, docs and quality, hold markdown agents wrote, of any
// length; fitNotes cuts the notes to fit the body.

func docsSection(current []proof.ProofItem, texts map[string]string) string {
	var b strings.Builder
	for _, item := range ofKind(current, proof.KindDocs) {
		b.WriteString(itemLine(item) + "\n\n")
		files := metaDocFiles(item.Meta)
		for _, f := range files {
			if f.summary != "" {
				fmt.Fprintf(&b, "- `%s`: %s\n", code(f.path), inline(f.summary))
			} else {
				fmt.Fprintf(&b, "- `%s`\n", code(f.path))
			}
		}
		if len(files) == 0 {
			if text := strings.TrimSpace(texts[item.ID]); text != "" {
				b.WriteString(text + "\n")
			}
		}
		b.WriteString("\n")
	}
	return section("Docs", b.String())
}

func qualitySection(current []proof.ProofItem, texts map[string]string) string {
	var b strings.Builder
	for _, item := range ofKind(current, proof.KindQuality) {
		b.WriteString(itemLine(item) + "\n\n")
		if text := strings.TrimSpace(texts[item.ID]); text != "" {
			b.WriteString(text + "\n\n")
		}
	}
	return section("Quality review", b.String())
}

// execute renders sections with tmpl into the final markdown, the footer
// appended when the template leaves it out.
func execute(tmpl *template.Template, sections PRBodySections) (string, error) {
	var b strings.Builder
	if err := tmpl.Execute(&b, sections); err != nil {
		return "", fmt.Errorf("render PR body template: %w", err)
	}
	markdown := strings.TrimSpace(b.String())
	if !strings.Contains(markdown, PRBodyMarker) {
		markdown = strings.TrimSpace(markdown + "\n\n" + sections.Footer)
	}
	return markdown + "\n", nil
}

// linkGrowth is how many bytes the body grows when gh rewrites its
// attachments' links: as measured, else UploadLinkBytes a link less its
// file name.
func linkGrowth(in PRBodyInput, attachments []string) int {
	if in.LinkGrowth > 0 {
		return in.LinkGrowth
	}
	growth := 0
	for _, name := range attachments {
		growth += max(0, UploadLinkBytes-len(name))
	}
	return growth
}

// shownNote is a note the body shows as text: a quality item, or a docs
// item without a file list. text is its whole text; where names its file
// and the order's page.
type shownNote struct {
	id, text, where string
}

// shownNotes lists the current notes whose text the body shows.
func shownNotes(current []proof.ProofItem, texts map[string]string, in PRBodyInput) []shownNote {
	var notes []shownNote
	for _, item := range current {
		shown := item.Kind == proof.KindQuality || (item.Kind == proof.KindDocs && len(metaDocFiles(item.Meta)) == 0)
		if text := texts[item.ID]; shown && strings.TrimSpace(text) != "" {
			notes = append(notes, shownNote{id: item.ID, text: text, where: noteWhere(item, in)})
		}
	}
	return notes
}

// closedTexts copies texts, closing in each the fences and <details> it
// leaves open, so nothing after a note falls inside one.
func closedTexts(texts map[string]string) map[string]string {
	out := maps.Clone(texts)
	if out == nil {
		out = map[string]string{}
	}
	for id, text := range out {
		out[id] = strings.TrimRight(text, "\n") + closers(text)
	}
	return out
}

// fitNotes cuts the notes by over bytes in all, sharing what is left
// fairly: notes are given equal shares, a note within its share keeps all
// of it, and what it leaves goes to the longer ones, so a short verdict is
// never cut while a long listing survives. A note over its share keeps its
// head and ends with its own truncation line naming its file. Each round
// cuts from the whole texts again. It reports false when no note can give
// up more.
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
		texts[n.id] = cutNote(n.text, share, n.where)
		left -= len(texts[n.id])
		after += len(texts[n.id])
	}
	return after < shown
}

// cutNote cuts text, a note, to share bytes when it is longer: its head,
// cut at the share (at the last newline only when that keeps most of it,
// else at a character), the fences and <details> it leaves open closed,
// then a line saying how many characters were cut and where the full note
// is. A share too small for the line keeps the line alone.
func cutNote(text string, share int, where string) string {
	if len(text) <= share {
		return text
	}
	notice := func(cut int) string {
		return fmt.Sprintf("\n\n_%s characters of this note were cut to fit GitHub's limit. The full note: %s._",
			thousands(cut), where)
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

// noteWhere names where a note's full text is: its file in the proof
// directory, and the order's page in Polaris.
func noteWhere(item proof.ProofItem, in PRBodyInput) string {
	var places []string
	if attachable(item.File) {
		file := item.File
		if dir := strings.TrimSpace(in.NotesDir); dir != "" {
			file = path.Join(filepath.ToSlash(dir), file)
		}
		places = append(places, "`"+code(file)+"`")
	}
	if page := strings.TrimSpace(in.IssuePage); page != "" {
		places = append(places, "the issue's page in Polaris, "+page)
	}
	if len(places) == 0 {
		return "the order's proof in Polaris"
	}
	return strings.Join(places, ", and ")
}

// thousands formats n with comma separators: 109412 is "109,412".
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
