package delivery

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/angelocarasig/polaris/proof"
)

const (
	// PRBodyMarker tags a PR description Polaris wrote.
	PRBodyMarker = "<!-- polaris:pr-body -->"
	// PRBodyTemplateFile is the optional section template in
	// .polaris/proof/. It is a Go text/template over PRBodySections.
	PRBodyTemplateFile = "pr-body.md"
)

// shortSHALen is how many characters of a commit SHA the body shows.
const shortSHALen = 7

// maxFailureMessage caps one test failure's message in the tests table.
const maxFailureMessage = 200

// PRBody is a rendered PR description and the proof files it references.
// Attachments are file names inside the order's proof directory, in the
// order the markdown references them; the markdown references each by that
// bare name, so the body file must sit in the proof directory.
type PRBody struct {
	Markdown    string
	Attachments []string
}

// PRBodyInput is everything the PR body shows.
type PRBodyInput struct {
	OrderID string
	// IssueKey is the tracker issue the PR fixes; empty for an order with no
	// issue.
	IssueKey  string
	Title     string
	Rationale string
	Plan      []string
	// Round is the review round; 0 is the original pipeline.
	Round    int
	Manifest proof.Manifest
	// StageStarts decides which items are superseded; see proof.Superseded.
	StageStarts proof.StageStarts
	// Texts holds the markdown of docs and quality items' files, by item ID.
	Texts map[string]string
	// Template replaces the default section layout when non-empty. See
	// PRBodySections for the fields it can use.
	Template string
	// NotesDir is where the order's proof files are on the machine Polaris
	// runs on, relative to the project; a note cut to fit names its files
	// there.
	NotesDir string
	// IssuePage is the order's page in Polaris, which shows the full
	// notes; empty when there is none.
	IssuePage string
	// LinkGrowth is how many bytes the body grew when its attachment links
	// were rewritten to upload URLs, as measured on a published body; 0
	// estimates it at UploadLinkBytes a link.
	LinkGrowth int
}

// PRBodySections are the rendered sections a custom template arranges. Each
// is empty or complete markdown ending in a blank line, heading included.
type PRBodySections struct {
	Summary     string
	Demo        string
	Screenshots string
	Tests       string
	Perf        string
	Docs        string
	Quality     string
	Footer      string
}

const defaultPRBodyTemplate = "{{.Summary}}{{.Demo}}{{.Screenshots}}{{.Tests}}{{.Perf}}{{.Docs}}{{.Quality}}{{.Footer}}"

// RenderPRBody renders the PR description for an order from its current
// (not superseded) proof. It is pure: the same input gives the same body. The
// footer, with PRBodyMarker, is appended when a custom template leaves it
// out. The body always fits MaxPRBodyBytes, its upload links' growth
// counted: when it would not, the docs and quality notes are cut, each
// keeping its title line and a fair share of its head and naming its file
// (fitNotes). The summary, the tests and perf tables and the attachments
// are never cut. It fails on a template that does not parse or execute,
// and with ErrPRBodyTooLong when the uncut parts alone pass the limit.
func RenderPRBody(in PRBodyInput) (PRBody, error) {
	current := currentItems(in.Manifest.Items, in.StageStarts)
	var attachments []string
	sections := PRBodySections{
		Summary:     summarySection(in),
		Demo:        demoSection(current, &attachments),
		Screenshots: screenshotsSection(current, &attachments),
		Tests:       testsSection(current),
		Perf:        perfSection(current),
		Footer:      footerSection(in),
	}
	texts := closedTexts(in.Texts)
	notes := shownNotes(current, texts, in)

	text := in.Template
	if strings.TrimSpace(text) == "" {
		text = defaultPRBodyTemplate
	}
	tmpl, err := template.New(PRBodyTemplateFile).Option("missingkey=error").Parse(text)
	if err != nil {
		return PRBody{}, fmt.Errorf("parse PR body template: %w", err)
	}
	render := func() (string, error) {
		sections.Docs = docsSection(current, texts)
		sections.Quality = qualitySection(current, texts)
		return execute(tmpl, sections)
	}
	markdown, err := render()
	if err != nil {
		return PRBody{}, err
	}
	limit := MaxPRBodyBytes - linkGrowth(in, referenced(markdown, attachments))
	for round := 0; len(markdown) > limit; round++ {
		if round == maxFitRounds || !fitNotes(texts, notes, len(markdown)-limit) {
			return PRBody{}, fmt.Errorf("%w: %d bytes with every note cut, %d allowed once its upload links grow; the summary, tests and perf tables are never cut",
				ErrPRBodyTooLong, len(markdown), limit)
		}
		if markdown, err = render(); err != nil {
			return PRBody{}, err
		}
	}
	return PRBody{Markdown: markdown, Attachments: referenced(markdown, attachments)}, nil
}

// currentItems drops superseded items, keeping manifest order.
func currentItems(items []proof.ProofItem, starts proof.StageStarts) []proof.ProofItem {
	superseded := proof.Superseded(items, starts)
	out := make([]proof.ProofItem, 0, len(items))
	for i, item := range items {
		if !superseded[i] {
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

// referenced keeps the attachments a (possibly custom) body still links to,
// in the order the body references them. A template may move sections, and
// uploaded links are named by that order.
func referenced(markdown string, attachments []string) []string {
	out := []string{}
	at := map[string]int{}
	for _, name := range attachments {
		if i := strings.Index(markdown, "]("+name+")"); i >= 0 {
			out = append(out, name)
			at[name] = i
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return at[out[i]] < at[out[j]] })
	return out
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
func summarySection(in PRBodyInput) string {
	if rationale := strings.TrimSpace(in.Rationale); rationale != "" {
		return section("Summary", rationale)
	}
	var b strings.Builder
	for _, step := range in.Plan {
		if step = inline(step); step != "" {
			fmt.Fprintf(&b, "- %s\n", step)
		}
	}
	if b.Len() > 0 {
		return section("Summary", b.String())
	}
	return section("Summary", inline(in.Title))
}

// demoSection shows the newest current video, alone in its paragraph so
// GitHub renders it as a player.
func demoSection(current []proof.ProofItem, attachments *[]string) string {
	videos := ofKind(current, proof.KindVideo)
	for i := len(videos) - 1; i >= 0; i-- {
		video := videos[i]
		if !attachable(video.File) {
			continue
		}
		*attachments = append(*attachments, video.File)
		return section("Demo", fmt.Sprintf("![demo](%s)\n\n%s", video.File, itemLine(video)))
	}
	return ""
}

func screenshotsSection(current []proof.ProofItem, attachments *[]string) string {
	var b strings.Builder
	for _, shot := range ofKind(current, proof.KindScreenshot) {
		if !attachable(shot.File) {
			continue
		}
		*attachments = append(*attachments, shot.File)
		fmt.Fprintf(&b, "%s\n\n![%s](%s)\n\n", itemLine(shot), altText(shot), shot.File)
	}
	return section("Screenshots", b.String())
}

// testsSection renders one summary table per tests item, items with
// failures first, each followed by its failures.
func testsSection(current []proof.ProofItem) string {
	items := ofKind(current, proof.KindTests)
	sort.SliceStable(items, func(i, j int) bool {
		return metaNumber(items[i].Meta, "failed") > 0 && metaNumber(items[j].Meta, "failed") <= 0
	})
	var b strings.Builder
	for _, item := range items {
		b.WriteString(itemLine(item))
		if runner := metaString(item.Meta, "runner"); runner != "" {
			fmt.Fprintf(&b, " · %s", inline(runner))
		}
		b.WriteString("\n\n| Passed | Failed | Skipped | Duration | Coverage |\n|---|---|---|---|---|\n")
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n\n",
			countCell(item.Meta, "passed"), countCell(item.Meta, "failed"), countCell(item.Meta, "skipped"),
			durationCell(item.Meta), coverageCell(item.Meta))
		failures := metaFailures(item.Meta)
		if len(failures) == 0 {
			continue
		}
		b.WriteString("| Failing test | Location | Message |\n|---|---|---|\n")
		for _, f := range failures {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(f.name), cell(f.location), cell(truncate(f.message, maxFailureMessage)))
		}
		b.WriteString("\n")
	}
	return section("Tests", b.String())
}

// perfSection renders one table per perf item, items with a regression
// first: each metric's runs, base and head medians with their
// interquartile and full ranges, the change, the threshold and the verdict
// Polaris judged.
func perfSection(current []proof.ProofItem) string {
	items := ofKind(current, proof.KindPerf)
	sort.SliceStable(items, func(i, j int) bool {
		return metaNumber(items[i].Meta, "regressions") > 0 && metaNumber(items[j].Meta, "regressions") <= 0
	})
	var b strings.Builder
	for _, item := range items {
		perf := metaPerf(item.Meta)
		b.WriteString(itemLine(item))
		if base := shortSHA(perf.BaseSHA); base != "" {
			fmt.Fprintf(&b, " · base `%s`", code(base))
		}
		b.WriteString("\n\n| Metric | Runs | Base | Head | Change | Threshold | Verdict |\n|---|---|---|---|---|---|---|\n")
		for _, m := range perf.Metrics {
			change := "—"
			if m.ChangePct != nil {
				change = fmt.Sprintf("%+.1f%%", *m.ChangePct)
			}
			threshold := "—"
			if m.ThresholdPct != nil {
				threshold = number(*m.ThresholdPct) + "%"
			}
			verdict := cell(m.Verdict)
			if m.Verdict == proof.PerfRegressed {
				verdict = "**" + verdict + "**"
			}
			fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %s | %s |\n",
				cell(fmt.Sprintf("%s (%s, %s is better)", m.Name, m.Unit, m.Better)), m.Runs,
				perfSide(m.Base, m.BaseIQR, m.BaseRange), perfSide(m.Head, m.HeadIQR, m.HeadRange), change, threshold, verdict)
		}
		b.WriteString("\n")
	}
	return section("Performance", b.String())
}

// metaPerf reads a perf item's meta in the shape proof.Add stored it; an
// unreadable one has no metrics.
func metaPerf(meta map[string]any) proof.PerfMeta {
	var perf proof.PerfMeta
	if data, err := json.Marshal(meta); err == nil {
		_ = json.Unmarshal(data, &perf)
	}
	return perf
}

// perfSide is a median with its interquartile range, which the verdict is
// judged by, and its full range: "8 (IQR 7.9–8.1, range 7.8–8.2)".
func perfSide(median float64, iqr, rng []float64) string {
	var spans []string
	if len(iqr) == 2 {
		spans = append(spans, fmt.Sprintf("IQR %s–%s", number(iqr[0]), number(iqr[1])))
	}
	if len(rng) == 2 {
		spans = append(spans, fmt.Sprintf("range %s–%s", number(rng[0]), number(rng[1])))
	}
	if len(spans) == 0 {
		return number(median)
	}
	return fmt.Sprintf("%s (%s)", number(median), strings.Join(spans, ", "))
}

func number(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func footerSection(in PRBodyInput) string {
	ref := fmt.Sprintf("Order `%s`", code(in.OrderID))
	if key := inline(in.IssueKey); key != "" {
		ref = "Fixes " + key
	}
	return fmt.Sprintf("---\n\n%s · Review round %d\n\n%s\n", ref, in.Round, PRBodyMarker)
}

// itemLine is an item's title, caption and the commit it was registered at.
func itemLine(item proof.ProofItem) string {
	title := inline(item.Title)
	if title == "" {
		title = string(item.Kind)
	}
	line := "**" + escapeEmphasis(title) + "**"
	if caption := inline(item.Caption); caption != "" {
		line += ": " + caption
	}
	sha := shortSHA(item.SHA)
	if sha == "" {
		sha = "no commit"
	}
	line += " · `" + code(sha) + "`"
	if dirty, _ := item.Meta["dirty"].(bool); dirty {
		line += " (uncommitted changes)"
	}
	return line
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > shortSHALen {
		return sha[:shortSHALen]
	}
	return sha
}

// attachableFile matches the proof file names the manifest writes,
// <itemID><ext>. Anything else is left out of the body: an agent-written
// manifest must not inject markdown or gh's '#' alt separator.
var attachableFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func attachable(file string) bool {
	return attachableFile.MatchString(file)
}

func altText(item proof.ProofItem) string {
	alt := inline(item.Title)
	if alt == "" {
		alt = string(item.Kind)
	}
	return strings.NewReplacer("[", "(", "]", ")").Replace(alt)
}

func escapeEmphasis(s string) string {
	return strings.ReplaceAll(s, "*", "\\*")
}

// code makes s safe inside an inline code span.
func code(s string) string {
	return strings.ReplaceAll(inline(s), "`", "'")
}

func truncate(s string, limit int) string {
	s = inline(s)
	if len([]rune(s)) <= limit {
		return s
	}
	return string([]rune(s)[:limit-1]) + "…"
}

// Tests meta, as phase 28 defines it. Numbers arrive from JSON as float64.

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

func countCell(meta map[string]any, key string) string {
	n := metaNumber(meta, key)
	if math.IsNaN(n) {
		return "—"
	}
	return fmt.Sprintf("%d", int64(n))
}

func durationCell(meta map[string]any) string {
	d := metaNumber(meta, "duration_s")
	if math.IsNaN(d) {
		return "—"
	}
	return fmt.Sprintf("%.1fs", d)
}

// coverageCell shows coverage_pct, or "—" when it is null or missing
// (unmeasured), never 0%.
func coverageCell(meta map[string]any) string {
	pct := metaNumber(meta, "coverage_pct")
	if math.IsNaN(pct) {
		return "—"
	}
	out := fmt.Sprintf("%.1f%%", pct)
	if delta := metaNumber(meta, "coverage_delta_pct"); !math.IsNaN(delta) {
		out += fmt.Sprintf(" (%+.1f)", delta)
	}
	return out
}

type testFailure struct{ name, location, message string }

func metaFailures(meta map[string]any) []testFailure {
	raw, _ := meta["failures"].([]any)
	out := make([]testFailure, 0, len(raw))
	for _, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		f := testFailure{name: metaString(m, "name"), message: metaString(m, "message")}
		if file := metaString(m, "file"); file != "" {
			f.location = file
			if line := metaNumber(m, "line"); !math.IsNaN(line) && line > 0 {
				f.location += fmt.Sprintf(":%d", int64(line))
			}
		}
		out = append(out, f)
	}
	return out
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
