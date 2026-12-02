package delivery

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"text/template"

	"github.com/angelocarasig/polaris/proof"
)

const (
	// PRBodyMarker tags a PR description Polaris wrote. It is the body's
	// last line and the only thing in it a reader does not see.
	PRBodyMarker = "<!-- polaris:pr-body -->"
	// PRBodyTemplateFile is the optional section template in
	// .polaris/proof/. It is a Go text/template over PRBodySections.
	PRBodyTemplateFile = "pr-body.md"
)

// shortSHALen is how many characters of a commit SHA the body shows.
const shortSHALen = 7

// PRBodyInput is everything the PR body shows.
type PRBodyInput struct {
	// IssueKey, Title and IssueURL name the tracker issue the PR delivers;
	// the key and URL are empty for an order with no issue.
	IssueKey  string
	Title     string
	IssueURL  string
	Rationale string
	Plan      []string
	Manifest  proof.Manifest
	// StageStarts decides which items are superseded; see proof.Superseded.
	StageStarts proof.StageStarts
	// Texts holds the markdown of docs and quality items' files, by item ID.
	Texts map[string]string
	// Template replaces the default section layout when non-empty. See
	// PRBodySections for the fields it can use.
	Template string
	// Repo is the GitHub repository as owner/repo, and PRNumber the PR the
	// body is for; commit links need both.
	Repo     string
	PRNumber int
	// BaseBranch is the branch the PR targets, and BaseSHA the order's base
	// commit, which main-side screenshots were taken at unless they say.
	BaseBranch string
	BaseSHA    string
	// Commits says, for each SHA the proof names (see ReferencedSHAs),
	// whether it is in the PR or on its base. A SHA missing from it is
	// neither, and is never shown.
	Commits map[string]Commit
	// Media holds each uploaded proof file's URL and pixel size, by file
	// name (see MediaFiles). A media item without a URL is left out.
	Media map[string]Media
}

// Media is an uploaded image or video: its URL, and for an image its size
// in pixels (0 when unknown).
type Media struct {
	URL    string
	Width  int
	Height int
}

// PRBodySections are the rendered sections a custom template arranges. Each
// is empty or complete markdown ending in a blank line, heading included.
type PRBodySections struct {
	Summary     string
	Ticket      string
	Demo        string
	Screenshots string
	Tests       string
	Perf        string
	Docs        string
	Notes       string
}

const defaultPRBodyTemplate = "{{.Summary}}{{.Ticket}}{{.Demo}}{{.Screenshots}}{{.Tests}}{{.Perf}}{{.Docs}}{{.Notes}}"

// RenderPRBody renders the PR description for an order from its current
// (not superseded) proof. It is pure: the same input gives the same body.
// The body is plain ASCII and ends with PRBodyMarker. It always fits
// MaxPRBodyBytes: when it would not, the docs and notes are cut, each
// keeping a fair share of its head (fitNotes). The summary, the ticket, the
// media and the tests and perf tables are never cut. It fails on a template
// that does not parse or execute, and with ErrPRBodyTooLong when the uncut
// parts alone pass the limit.
func RenderPRBody(in PRBodyInput) (string, error) {
	current := currentItems(in.Manifest.Items, in.StageStarts)
	texts := in.noteTexts()
	screens, traces := bodyShots(in, current)
	sections := PRBodySections{
		Summary:     summarySection(in, current, texts),
		Ticket:      ticketSection(in),
		Demo:        demoSection(in, current),
		Screenshots: screenshotsSection(in, screens),
		Tests:       testsSection(in, current),
		Perf:        perfSection(in, current, texts, traces),
	}
	notes := shownNotes(current, texts)

	text := in.Template
	if strings.TrimSpace(text) == "" {
		text = defaultPRBodyTemplate
	}
	tmpl, err := template.New(PRBodyTemplateFile).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("parse PR body template: %w", err)
	}
	render := func() (string, error) {
		sections.Docs = in.docsSection(current, texts)
		sections.Notes = notesSection(current, texts)
		return execute(tmpl, sections)
	}
	markdown, err := render()
	if err != nil {
		return "", err
	}
	for round := 0; len(markdown) > MaxPRBodyBytes; round++ {
		// A later round asks for more than the excess: a cut snaps back to
		// a line end, so asking for a few bytes may cut nothing more.
		over := len(markdown) - MaxPRBodyBytes + round*fitSlack
		if round == maxFitRounds || !fitNotes(texts, notes, over) {
			return "", fmt.Errorf("%w: %d bytes with every note cut, %d allowed; the summary, media, tests and perf tables are never cut",
				ErrPRBodyTooLong, len(markdown), MaxPRBodyBytes)
		}
		if markdown, err = render(); err != nil {
			return "", err
		}
	}
	return markdown, nil
}

// currentItems drops superseded items and those a later item replaces
// (proof.MetaReplaces), keeping manifest order.
func currentItems(items []proof.ProofItem, starts proof.StageStarts) []proof.ProofItem {
	superseded := proof.Superseded(items, starts)
	replaced := proof.Replaced(items)
	out := make([]proof.ProofItem, 0, len(items))
	for i, item := range items {
		if !superseded[i] && !replaced[item.ID] {
			out = append(out, item)
		}
	}
	return out
}

func ofKind(items []proof.ProofItem, kind proof.Kind) []proof.ProofItem {
	var out []proof.ProofItem
	for _, item := range items {
		if item.Kind == kind {
			out = append(out, item)
		}
	}
	return out
}

// MediaFile is a proof file the body shows, to upload before rendering it.
type MediaFile struct {
	File  string
	Title string
}

// MediaFiles lists the current proof media the body can show: the newest
// demo video, then every screenshot it shows (see shownScreenshots), in
// manifest order. Only files named as the manifest names them are listed;
// see attachable.
func MediaFiles(manifest proof.Manifest, starts proof.StageStarts) []MediaFile {
	current := currentItems(manifest.Items, starts)
	var out []MediaFile
	if video, ok := demoVideo(current); ok {
		out = append(out, MediaFile{File: video.File, Title: video.Title})
	}
	for _, shot := range shownScreenshots(current) {
		out = append(out, MediaFile{File: shot.File, Title: shot.Title})
	}
	return out
}

// ReferencedSHAs lists the commits the current proof names, and baseSHA:
// the ones a body may link, once the caller has found which are in the PR
// and which on its base. Beside each item's evidence commit (evidenceSHA)
// and the perf base commits, it lists the SHA-looking tokens of the text
// the body shows, texts being the notes' and docs' files by item ID; a
// token that names no commit is left out by the caller's lookup.
func ReferencedSHAs(manifest proof.Manifest, starts proof.StageStarts, texts map[string]string, baseSHA string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(sha string) {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if len(sha) >= shortSHALen && !seen[sha] {
			seen[sha] = true
			out = append(out, sha)
		}
	}
	add(baseSHA)
	for _, item := range currentItems(manifest.Items, starts) {
		if item.Kind != proof.KindPerf {
			add(evidenceSHA(item))
		}
	}
	for _, item := range perfItems(manifest.Items) {
		add(evidenceSHA(item))
		add(metaPerf(item.Meta).BaseSHA)
	}
	for _, sha := range textSHAs(manifest, starts, texts) {
		add(sha)
	}
	return out
}

// evidenceSHA is the commit an item's evidence was taken at: its commit
// meta when set (a main screenshot's base, a trace taken at an earlier
// head), for perf the head_sha it measured, else the commit it was
// registered at.
func evidenceSHA(item proof.ProofItem) string {
	if sha := metaString(item.Meta, "commit"); sha != "" {
		return sha
	}
	if sha := metaString(item.Meta, "head_sha"); item.Kind == proof.KindPerf && sha != "" {
		return sha
	}
	return item.SHA
}

func section(heading, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	return "## " + heading + "\n\n" + body + "\n\n"
}

// summarySection is the order's rationale, which the schedule skill writes
// as a reviewer-facing summary of what the order delivers and why. Without
// one it lists the plan, then falls back to the title.
func summarySection(in PRBodyInput, current []proof.ProofItem, texts map[string]string) string {
	// The driver's summary note, the latest one, outranks the rationale the
	// order started from: it says what was done, not what was asked.
	for i := len(current) - 1; i >= 0; i-- {
		if !proof.IsSummary(current[i]) {
			continue
		}
		if _, text := splitTitle(texts[current[i].ID]); strings.TrimSpace(text) != "" {
			return section("Summary", text)
		}
	}
	if rationale := strings.TrimSpace(Clean(in.Rationale)); rationale != "" {
		return section("Summary", rationale)
	}
	var b strings.Builder
	for _, step := range in.Plan {
		if step = inline(Clean(step)); step != "" {
			fmt.Fprintf(&b, "- %s\n", step)
		}
	}
	if b.Len() > 0 {
		return section("Summary", b.String())
	}
	return section("Summary", inline(in.Title))
}

// ticketSection links the tracker issue, and leaves the related links and
// other PRs for the author to fill in.
func ticketSection(in PRBodyInput) string {
	issue := ""
	if key := inline(in.IssueKey); key != "" {
		issue = key
		if title := inline(in.Title); title != "" {
			issue += ": " + title
		}
		issue = strings.NewReplacer("[", "(", "]", ")").Replace(issue)
		if link := strings.TrimSpace(in.IssueURL); link != "" {
			issue = "[" + issue + "](" + link + ")"
		}
	}
	line := func(label, value string) string {
		if value == "" {
			return "- **" + label + ":**\n"
		}
		return "- **" + label + ":** " + value + "\n"
	}
	return section("Ticket", line("Issue", issue)+line("Related links", "")+line("Other PRs", ""))
}

// execute renders sections with tmpl into the final markdown: plain ASCII,
// ending with the marker.
func execute(tmpl *template.Template, sections PRBodySections) (string, error) {
	var b strings.Builder
	if err := tmpl.Execute(&b, sections); err != nil {
		return "", fmt.Errorf("render PR body template: %w", err)
	}
	markdown := strings.TrimSpace(strings.ReplaceAll(b.String(), PRBodyMarker, ""))
	markdown = ASCII(markdown)
	if markdown == "" {
		return PRBodyMarker + "\n", nil
	}
	return markdown + "\n\n" + PRBodyMarker + "\n", nil
}

// itemTitle is an item's title for a reader, or its kind.
func itemTitle(item proof.ProofItem) string {
	if title := inline(Clean(item.Title)); title != "" {
		return title
	}
	return string(item.Kind)
}

// attachableFile matches the proof file names the manifest writes,
// <itemID><ext>. Anything else is left out of the body: an agent-written
// manifest must not inject markdown.
var attachableFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func attachable(file string) bool {
	return attachableFile.MatchString(file)
}

// Meta readers. Numbers arrive from JSON as float64.

func metaNumber(meta map[string]any, key string) float64 {
	switch v := meta[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return math.NaN()
	}
}

func metaString(meta map[string]any, key string) string {
	s, _ := meta[key].(string)
	return strings.TrimSpace(s)
}
