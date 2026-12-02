package delivery

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/proof"
)

func TestImageSize(t *testing.T) {
	tests := []struct {
		name             string
		w, h, maxW, maxH int
		wantW, wantH     int
	}{
		{"phone shot to 400 tall", 440, 956, ImageColumn, ImageHeight, 184, 400},
		{"retina phone shot", 1179, 2556, ImageColumn, ImageHeight, 185, 400},
		{"wide strip across two columns", 1092, 782, 2 * ImageColumn, ImageHeight, 400, 286},
		{"Instruments window", 1600, 1000, 360, 300, 360, 225},
		{"square in a phone column", 800, 800, ImageColumn, ImageHeight, 200, 200},
		{"unknown size", 0, 0, ImageColumn, ImageHeight, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h := imageSize(tt.w, tt.h, tt.maxW, tt.maxH)
			if w != tt.wantW || h != tt.wantH {
				t.Fatalf("imageSize(%d, %d) = %d x %d, want %d x %d", tt.w, tt.h, w, h, tt.wantW, tt.wantH)
			}
		})
	}
	if got := img(Media{URL: "u"}, "a", ImageColumn, ImageHeight); got != `<img src="u" alt="a" width="200">` {
		t.Errorf("img of unknown size = %s", got)
	}
	// A pair's images take one height: the lower each fits the box at.
	for _, tt := range []struct {
		name  string
		media []Media
		want  int
	}{
		{"same shape", []Media{{Width: 1600, Height: 1000}, {Width: 1600, Height: 1000}}, 225},
		{"a taller window", []Media{{Width: 1600, Height: 1000}, {Width: 1600, Height: 1200}}, 225},
		{"a narrower window", []Media{{Width: 1200, Height: 1000}, {Width: 1600, Height: 1000}}, 225},
		{"one unknown", []Media{{}, {Width: 1600, Height: 800}}, 180},
		{"none known", []Media{{}, {}}, 300},
	} {
		if got := rowHeight(imageBox{360, 300}, tt.media...); got != tt.want {
			t.Errorf("rowHeight %s = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestBadges(t *testing.T) {
	tests := []struct{ got, want string }{
		{badge("Minor difference", colorBlue, "Minor difference"), `<img src="https://img.shields.io/badge/Minor%20difference-0969da" alt="Minor difference">`},
		{badge("1519", colorGreen, "1519 passed"), `<img src="https://img.shields.io/badge/1519-2ea043" alt="1519 passed">`},
		{badgeURL("Long-strip_ok", colorGrey), "https://img.shields.io/badge/Long--strip__ok-6e7781"},
		{PRBodyInput{}.resultCell(proof.ResultIdentical, ""), `<img src="https://img.shields.io/badge/Identical-2ea043" alt="Identical">`},
		{PRBodyInput{}.resultCell(proof.ResultBroken, "The <b> tag & `code`"), `<img src="https://img.shields.io/badge/Broken-cf222e" alt="Broken"><br><br>The &lt;b&gt; tag &amp; <code>code</code>`},
		{PRBodyInput{}.resultCell("", "Only a note."), "Only a note."},
		{countBadge(map[string]any{"skipped": 0.0}, "skipped", colorGrey, true), ""},
		{countBadge(map[string]any{"failed": 0.0}, "failed", colorRed, false), `<img src="https://img.shields.io/badge/0-cf222e" alt="0 failed">`},
		{countBadge(map[string]any{}, "passed", colorGreen, false), ""},
	}
	for i, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%d: got %s, want %s", i, tt.got, tt.want)
		}
	}
}

func TestCommitLinks(t *testing.T) {
	in := PRBodyInput{Repo: "o/r", PRNumber: 7, Commits: map[string]Commit{
		shaPilot: {SHA: shaPilot, InPR: true},
		shaBase:  {SHA: shaBase},
		// A commit a message rewrite replaced: the proof names the old SHA,
		// the PR holds the new one.
		shaStale: {SHA: shaHead, InPR: true},
	}}
	tests := []struct {
		name, sha, want string
	}{
		{"in the PR", shaPilot, " ([`0559032`](https://github.com/o/r/pull/7/commits/" + shaPilot + "))"},
		{"in the PR by short SHA", "0559032", " ([`0559032`](https://github.com/o/r/pull/7/commits/" + shaPilot + "))"},
		{"on the base", shaBase, " ([`65f2c6d`](https://github.com/o/r/commit/" + shaBase + "))"},
		{"rewritten", shaStale, " ([`c2d1d9d`](https://github.com/o/r/pull/7/commits/" + shaHead + "))"},
		{"unknown", "deadbeefdeadbeef", ""},
		{"too short to match", "0559", ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := in.commitRef(tt.sha); got != tt.want {
				t.Fatalf("commitRef(%q) = %q, want %q", tt.sha, got, tt.want)
			}
		})
	}
	if got := in.commitHTML(shaBase); got != `<a href="https://github.com/o/r/commit/`+shaBase+`"><code>65f2c6d</code></a>` {
		t.Errorf("commitHTML = %s", got)
	}
	// A PR commit needs the PR's number; a base commit does not.
	in.PRNumber = 0
	if in.commitRef(shaPilot) != "" || in.commitRef(shaBase) == "" {
		t.Error("without a PR number, a PR commit was linked or the base was not")
	}
	in.Repo = ""
	if in.commitRef(shaBase) != "" {
		t.Error("without a repository, a commit was linked")
	}
}

func TestDemoteHeadings(t *testing.T) {
	in := "# Title\nText under it.\n## Sub ##\n- a point\n\nSetext\n------\n```\n# not a heading\n```\n#hashtag stays\n"
	want := "**Title**\n\nText under it.\n\n**Sub**\n\n- a point\n\n**Setext**\n\n```\n# not a heading\n```\n#hashtag stays\n"
	if got := DemoteHeadings(in); got != want {
		t.Fatalf("DemoteHeadings =\n%q\nwant\n%q", got, want)
	}
}

func TestClean(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Fixed by student-wu3 in fix round 2.", "Fixed by in."},
		{"WU3's baseline (pilot-1) held.", "baseline held."},
		{"See `.polaris/state/proof/ALE-1/q1.md` and CLAUDE.md for it.", "See and for it."},
		{"Finding a11y:reader.main:FilterButton is fixed.", "Finding is fixed."},
		{"p95 was 532.8499999999999 ms, 0.12345 s", "p95 was 533 ms, 0.12 s"},
		{"  - indented item by tester-2", "  - indented item by"},
		{"Plain text keeps its (parentheses).", "Plain text keeps its (parentheses)."},
	}
	for _, tt := range tests {
		if got := Clean(tt.in); got != tt.want {
			t.Errorf("Clean(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRound(t *testing.T) {
	for in, want := range map[float64]string{532.85: "533", 94.93: "94.9", 27.12: "27.1", 3.456: "3.46", 10: "10", -0.001: "0", 0.5: "0.5"} {
		if got := Round(in); got != want {
			t.Errorf("Round(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestMetricLabel(t *testing.T) {
	for name, want := range map[string]string{
		"Reader First Page p95 (ms, lower is better)": "Reader first page",
		"reader_scroll_p95_ms":                        "Reader scroll",
		"cold launch":                                 "Cold launch",
		"UI hang rate %":                              "UI hang rate",
		// ALE-4's names, registered without labels.
		"idle-cpu-home-rebase":                  "Idle CPU home",
		"idle-cpu-src-hero":                     "Idle CPU source hero",
		"mem-footprint-src-hero":                "Memory footprint source hero",
		"idle-cpu-source-home-hero-vs-f70c54c6": "Idle CPU source home hero",
		"scroll_fps_p50":                        "Scroll FPS",
	} {
		if got := metricLabel(proof.PerfMetric{Name: name}); got != want {
			t.Errorf("metricLabel(%q) = %q, want %q", name, got, want)
		}
	}
	if got := metricLabel(proof.PerfMetric{Name: "x_p95", Label: "Library open"}); got != "Library open" {
		t.Errorf("a metric's label = %q, want it as given", got)
	}
}

// TestScreenshotsWithoutMetadata shows shots registered without row
// fields, when no shot has them, on rows of their own, in plain words,
// with the caption as the result's note.
func TestScreenshotsWithoutMetadata(t *testing.T) {
	items := []proof.ProofItem{
		{ID: "x1", Kind: proof.KindScreenshot, Title: "reader.main.page-failed", Caption: "The retry button shows.", File: "x1.png", SHA: shaPilot, Stage: "pilot", CreatedAt: bodyT0},
		{ID: "x2", Kind: proof.KindScreenshot, Title: "Long strip, joined", File: "x2.png", SHA: shaPilot, Stage: "pilot", CreatedAt: bodyT0},
	}
	media := map[string]Media{
		"x1.png": {URL: "https://example.com/x1", Width: 440, Height: 956},
		"x2.png": {URL: "https://example.com/x2", Width: 1092, Height: 782},
	}
	body, err := RenderPRBody(PRBodyInput{Manifest: proof.Manifest{Items: items}, Media: media})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<tr><td>Page failed</td><td><img src="https://example.com/x1" alt="The retry button shows." width="184" height="400"></td><td>The retry button shows.</td></tr>`,
		`<tr><td>Long strip, joined</td><td><img src="https://example.com/x2" alt="Long strip, joined on the branch" width="200" height="143"></td><td></td></tr>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s", want)
		}
	}
}

// TestWideBranchShotSpansBothColumns gives a wide branch shot with no main
// counterpart both image columns.
func TestWideBranchShotSpansBothColumns(t *testing.T) {
	in := ale1Input(t)
	in.Manifest.Items = append(in.Manifest.Items, proof.ProofItem{ID: "x2", Kind: proof.KindScreenshot, Title: "strip-joined", File: "x2.png",
		SHA: shaPilot, Stage: "pilot", CreatedAt: bodyT0.Add(time.Hour), Meta: meta(t, `{"screen":"Long strip, joined","group":"Reader","side":"branch"}`)})
	in.Media["x2.png"] = Media{URL: "https://example.com/x2", Width: 1092, Height: 782}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `<tr><td>Long strip, joined</td><td colspan="2" align="center"><img src="https://example.com/x2" alt="Long strip, joined on the branch" width="400" height="286"></td><td></td></tr>`
	if !strings.Contains(body, want) {
		t.Errorf("body lacks %s", want)
	}
}

// TestPerformanceTraces puts a profiler's Instruments pair in the
// Performance section, never in Screenshots, each capture on a row of its
// own across the table so it can be read, and shows the section for the
// pair alone when no metric was registered. Each side links the commit it
// was taken at, as ALE-4's did not: its branch trace was taken at an
// earlier head than the PR's, so the pair's two sides and the PR head are
// three commits.
func TestPerformanceTraces(t *testing.T) {
	items := []proof.ProofItem{
		{ID: "t1", Kind: proof.KindScreenshot, Title: "hero-main", File: "t1.png", SHA: shaHead, Stage: "profile", CreatedAt: bodyT0,
			Meta: meta(t, `{"screen":"Cover strip, idle 20 s","group":"Time Profiler","side":"main","section":"performance","commit":"`+shaBase+`"}`)},
		{ID: "t2", Kind: proof.KindScreenshot, Title: "hero-branch", File: "t2.png", SHA: shaHead, Stage: "profile", CreatedAt: bodyT0,
			Meta: meta(t, `{"screen":"Cover strip, idle 20 s","group":"Time Profiler","side":"branch","section":"performance","commit":"`+shaPilot+`","result":"changed","note":"CPU falls from 13 s to 0.2 s of the 20 s."}`)},
	}
	in := PRBodyInput{Manifest: proof.Manifest{Items: items}, Repo: ale1Repo, PRNumber: ale1PR, BaseSHA: shaBase,
		Commits: map[string]Commit{shaBase: {SHA: shaBase}, shaPilot: {SHA: shaPilot, InPR: true}, shaHead: {SHA: shaHead, InPR: true}},
		Media: map[string]Media{"t1.png": {URL: "https://example.com/t1", Width: 1600, Height: 1000},
			"t2.png": {URL: "https://example.com/t2", Width: 1600, Height: 1000}}}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "## Screenshots") {
		t.Errorf("a performance pair reached Screenshots:\n%s", body)
	}
	want := "## Performance\n\n<details>\n<summary>Show the Instruments traces</summary>\n\n<table>\n" +
		`<tr><th>Screen</th><th>Result</th></tr>` + "\n" +
		`<tr><td colspan="2"><b>Time Profiler</b></td></tr>` + "\n" +
		`<tr><td>Cover strip, idle 20 s</td><td><img src="https://img.shields.io/badge/Changed-cf222e" alt="Changed"><br><br>CPU falls from 13 s to 0.2 s of the 20 s.</td></tr>` + "\n" +
		`<tr><td colspan="2"><b>Main</b> (<a href="https://github.com/aletheia-ios/aletheia/commit/` + shaBase + `"><code>65f2c6d</code></a>)<br>` +
		`<img src="https://example.com/t1" alt="Cover strip, idle 20 s on main" width="800"></td></tr>` + "\n" +
		`<tr><td colspan="2"><b>Branch</b> (<a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/` + shaPilot + `"><code>0559032</code></a>)<br>` +
		`<img src="https://example.com/t2" alt="Cover strip, idle 20 s on the branch" width="800"></td></tr>` + "\n" +
		"</table>\n\n</details>\n\n"
	if !strings.Contains(body, want) {
		t.Errorf("Performance section:\n%s\nwant it to hold:\n%s", body, want)
	}
	if strings.Contains(body, "c2d1d9d") {
		t.Errorf("the PR head, at which no trace was taken, is linked:\n%s", body)
	}
	if got := strings.Join(ReferencedSHAs(in.Manifest, nil, nil, shaBase), " "); !strings.Contains(got, shaPilot) {
		t.Errorf("ReferencedSHAs lacks the branch trace's commit: %s", got)
	}
}

// TestScreenshotColumnsOfMixedCommits links each image's own commit under
// it when a column's shots were taken at different commits, and keeps the
// column header to "Branch" alone.
func TestScreenshotColumnsOfMixedCommits(t *testing.T) {
	in := ale1Input(t)
	for i, item := range in.Manifest.Items {
		if item.Kind == proof.KindScreenshot && item.Title == "separator.loading" && proof.ReadShotMeta(item.Meta).Side == proof.SideBranch {
			// Taken at another commit than the pilot's other shots.
			in.Manifest.Items[i].Meta["commit"] = shaHead
		}
	}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, `<th width="200">Branch</th>`) {
		t.Errorf("the Branch header names a commit its shots do not share:\n%s", body)
	}
	if !strings.Contains(body, `<th width="200">Main (<a href="https://github.com/aletheia-ios/aletheia/commit/`+shaBase+`"><code>65f2c6d</code></a>)</th>`) {
		t.Errorf("the Main header lost its shared commit:\n%s", body)
	}
	for _, want := range []string{
		`alt="Loading on the branch" width="184" height="400"><br><sub><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/` + shaHead + `"><code>c2d1d9d</code></a></sub>`,
		`alt="Up next on the branch" width="184" height="400"><br><sub><a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/` + shaPilot + `"><code>0559032</code></a></sub>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s", want)
		}
	}
}

// TestScreenshotsShowOnlyTheLatestRun is ALE-4: a pilot run at the head
// commit registered loose shots, a later pilot at the same commit
// registered them again with row meta, and a tutor's loose shots sat
// beside them. Only the latest pilot's shots are shown and uploaded; the
// loose ones would each have taken a row of their own.
func TestScreenshotsShowOnlyTheLatestRun(t *testing.T) {
	in := ale1Input(t)
	// Pilots are agents of the drive stage, not stages: nothing records
	// when the last one started.
	in.StageStarts = nil
	for i := range in.Manifest.Items {
		if in.Manifest.Items[i].Stage == "pilot" {
			in.Manifest.Items[i].AgentID = "pilot-4"
		}
	}
	at := bodyT0.Add(-time.Hour)
	legacy := []proof.ProofItem{
		{ID: "old1", Kind: proof.KindScreenshot, Title: "Branch: Home top", File: "old1.png", SHA: shaPilot, Stage: "pilot", AgentID: "pilot-3", CreatedAt: at},
		{ID: "old2", Kind: proof.KindScreenshot, Title: "Main: Library", File: "old2.png", SHA: shaPilot, Stage: "pilot", AgentID: "pilot-3", CreatedAt: at},
		{ID: "tut1", Kind: proof.KindScreenshot, Title: "Wall after 10 s", File: "tut1.png", SHA: shaPilot, Stage: "tutor", AgentID: "teacher-1", CreatedAt: at},
	}
	in.Manifest.Items = append(legacy, in.Manifest.Items...)
	for _, item := range legacy {
		in.Media[item.File] = Media{URL: "https://example.com/" + item.ID, Width: 440, Height: 956}
	}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"example.com", "Other screens", "Home top"} {
		if strings.Contains(body, gone) {
			t.Errorf("body shows an earlier run's shots (%q)", gone)
		}
	}
	if !strings.Contains(body, "Show 15 screenshots") {
		t.Errorf("body lost the latest run's screenshots")
	}
	for _, f := range MediaFiles(in.Manifest, in.StageStarts) {
		if strings.HasPrefix(f.File, "old") || strings.HasPrefix(f.File, "tut") {
			t.Errorf("MediaFiles uploads %s, an earlier run's shot", f.File)
		}
	}
}

// TestScreenshotsSkipMediaNotUploaded leaves out a shot whose upload is
// unknown rather than link a local file.
func TestScreenshotsSkipMediaNotUploaded(t *testing.T) {
	in := ale1Input(t)
	in.Media = nil
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "## Demo") || strings.Contains(body, "## Screenshots") || strings.Contains(body, ".png") {
		t.Errorf("media with no upload reached the body:\n%s", body)
	}
}

// longNote is a quality note of about n bytes: a findings summary, then a
// long violation listing, as ALE-10's audit registered.
func longNote(n int, line string) string {
	var b strings.Builder
	b.WriteString("Findings: 3 blocking, 412 minor.\n\n```\n")
	for b.Len() < n {
		b.WriteString(line)
	}
	b.WriteString("```\n\nEnd of listing.\n")
	return b.String()
}

func listing(n int, line string) string {
	return strings.Repeat(line, n/len(line)+1)[:n]
}

// qualityNotes builds a manifest of quality notes, one per text, titled
// "note <i>", and their texts by ID.
func qualityNotes(texts ...string) (proof.Manifest, map[string]string) {
	m := proof.Manifest{OrderID: "ALE-10"}
	byID := map[string]string{}
	for i, text := range texts {
		id := fmt.Sprintf("q%d", i+1)
		m.Items = append(m.Items, proof.ProofItem{
			ID: id, Kind: proof.KindQuality, Title: fmt.Sprintf("note %d", i+1), File: id + ".md",
			SHA: "5c28b74a", Stage: "audit", CreatedAt: bodyT0.Add(time.Duration(i) * time.Minute),
		})
		byID[id] = text
	}
	return m, byID
}

// TestRenderPRBodyFitsGitHubsLimit is ALE-10: its quality note listed every
// violation, 115,593 characters, and GitHub refused the body. The body now
// always fits MaxPRBodyBytes: the oversized note keeps its head and ends
// with a line saying how much was cut. The media and tables stay whole.
func TestRenderPRBodyFitsGitHubsLimit(t *testing.T) {
	in := ale1Input(t)
	m, texts := qualityNotes(longNote(120_000, "Sources/Reader/Zoom.swift:12: comment explains what, not why\n"))
	for i := range m.Items {
		m.Items[i].SHA = shaHead // beside the fixture's note, not replacing it
	}
	in.Manifest.Items = append(in.Manifest.Items, m.Items...)
	for id, text := range texts {
		in.Texts[id] = text
	}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(body) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes, want at most %d", len(body), MaxPRBodyBytes)
	}
	full, err := RenderPRBody(ale1Input(t))
	if err != nil {
		t.Fatal(err)
	}
	head := full[:strings.Index(full, "## Docs")]
	if !strings.HasPrefix(body, head) {
		t.Error("the sections before the notes changed when a note was cut")
	}
	if !strings.Contains(body, "characters of this note were cut to fit GitHub's limit._") || strings.Contains(body, "End of listing.") {
		t.Error("the long note was not cut")
	}
	if strings.Count(body, "```")%2 != 0 {
		t.Error("the cut left a code fence open")
	}
	if !strings.HasSuffix(body, PRBodyMarker+"\n") {
		t.Error("the marker is missing")
	}
}

// TestRenderPRBodyCutsEachNoteFairly is ALE-10's real shape: short
// verdicts beside two long listings. The short ones stay whole; only the
// long ones shrink, each to its own head.
func TestRenderPRBodyCutsEachNoteFairly(t *testing.T) {
	short := []string{
		"lint: 2093 findings in 250 files\n",
		"Repo-wide counts: 2093 lint findings, 272 MARK comments.\n",
		"Verdict: the hook blocks new violations and lets the old ones through.\n",
	}
	lint := "```\n" + listing(62_000, "Sources/Reader/Zoom.swift:12:5: warning: [OrderedImports] sort import statements\n") + "\n```\n"
	comments := "```\n" + listing(41_000, "Sources/Library/Shelf.swift:88: // MARK: - Layout\n") + "\n```\n"
	m, texts := qualityNotes(short[0], lint, comments, short[1], short[2])
	body, err := RenderPRBody(PRBodyInput{Title: "Lint the reader", Manifest: m, Texts: texts})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(body) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes, want at most %d", len(body), MaxPRBodyBytes)
	}
	for i := 1; i <= 5; i++ {
		if !strings.Contains(body, fmt.Sprintf("**note %d**", i)) {
			t.Errorf("note %d's title line is missing", i)
		}
	}
	for i, text := range short {
		if !strings.Contains(body, strings.TrimSpace(text)) {
			t.Errorf("short note %d was cut", i+1)
		}
	}
	if n := strings.Count(body, "characters of this note were cut"); n != 2 {
		t.Errorf("%d notes cut, want the two long listings", n)
	}
	for _, head := range []string{"Zoom.swift:12:5: warning", "Shelf.swift:88"} {
		if strings.Count(body, head) < 50 {
			t.Errorf("listing %q kept %d lines, want a fair share", head, strings.Count(body, head))
		}
	}
}

// TestRenderPRBodyClosesWhatItCuts closes every construct a cut leaves
// open before its truncation line and the marker: fences of any length and
// <details>.
func TestRenderPRBodyClosesWhatItCuts(t *testing.T) {
	tilde := "<details><summary>Lint</summary>\n\n~~~~text\n```\nnot a close\n" + listing(80_000, "warning: line\n")
	backticks := "`````\n````\n" + listing(80_000, "MARK: line\n")
	m, texts := qualityNotes(tilde, backticks)
	body, err := RenderPRBody(PRBodyInput{Title: "Lint", Manifest: m, Texts: texts})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	fence, details := "", 0
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, string(fence[0])) == "" {
				fence = ""
			}
			continue
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			fence = strings.TrimRight(trimmed, "abcdefghijklmnopqrstuvwxyz")
			continue
		}
		details += strings.Count(line, "<details>") - strings.Count(line, "</details>")
		if (strings.Contains(line, "were cut to fit GitHub's limit") || strings.Contains(line, PRBodyMarker)) && details != 0 {
			t.Fatalf("%q lies inside an open <details>", line)
		}
	}
	if fence != "" || details != 0 {
		t.Fatalf("the body ends inside fence %q, %d open <details>", fence, details)
	}
}

// TestRenderPRBodyRefusesWhatCannotBeCut: when the parts never cut (here
// the summary) alone pass the limit, rendering fails with
// ErrPRBodyTooLong, which publish_pr treats as final.
func TestRenderPRBodyRefusesWhatCannotBeCut(t *testing.T) {
	in := ale1Input(t)
	in.Rationale = strings.Repeat("A very long summary. ", 4000)
	if _, err := RenderPRBody(in); !errors.Is(err, ErrPRBodyTooLong) {
		t.Fatalf("render = %v, want ErrPRBodyTooLong", err)
	}
}

// TestNoteSHAsAreLinked links the commit SHAs a note names, bare or in a
// code span, by where each is: on the base, or in the PR. A SHA naming no
// known commit, a hex word with no digit, and SHAs inside a URL, a link or
// a fenced block stay as written.
func TestNoteSHAsAreLinked(t *testing.T) {
	note := "Base `65f2c6d1` and fix 05590320 landed.\n" +
		"Dropped: `040b1264` in the rebase; the word `deadbeef` and cafebabe stay.\n" +
		"See https://example.com/c2d1d9d9e7b93a7b52983631f82ce39d1e43e72d and [c2d1d9d](https://example.com/x).\n" +
		"```\n05590320\n```\n"
	in := PRBodyInput{Repo: ale1Repo, PRNumber: ale1PR, BaseSHA: shaBase,
		Manifest: proof.Manifest{Items: []proof.ProofItem{{ID: "q", Kind: proof.KindQuality, Title: "Rebase", SHA: shaHead, CreatedAt: bodyT0}}},
		Texts:    map[string]string{"q": note},
		Commits:  map[string]Commit{shaBase: {SHA: shaBase}, shaPilot: {SHA: shaPilot, InPR: true}, shaHead: {SHA: shaHead, InPR: true}}}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	want := "Base [`65f2c6d`](https://github.com/aletheia-ios/aletheia/commit/" + shaBase + ") and fix " +
		"[`0559032`](https://github.com/aletheia-ios/aletheia/pull/1/commits/" + shaPilot + ") landed.\n" +
		"Dropped: `040b1264` in the rebase; the word `deadbeef` and cafebabe stay.\n" +
		"See https://example.com/c2d1d9d9e7b93a7b52983631f82ce39d1e43e72d and [c2d1d9d](https://example.com/x).\n" +
		"```\n05590320\n```"
	if !strings.Contains(body, want) {
		t.Errorf("note:\n%s\nwant:\n%s", body, want)
	}
	// The SHA in a result note is linked inside its HTML cell.
	if got := in.resultCell(proof.ResultWorks, "Trace taken at 05590320."); !strings.Contains(got,
		`Trace taken at <a href="https://github.com/aletheia-ios/aletheia/pull/1/commits/`+shaPilot+`"><code>0559032</code></a>.`) {
		t.Errorf("result cell = %s", got)
	}
}

// TestDocsAsDotPoints shows a docs note as the scribe wrote it: its dot
// points kept and its headings demoted, its title line dropped; a lone
// paragraph as it is; and a file list as one dot point per file.
func TestDocsAsDotPoints(t *testing.T) {
	docs := func(text string, files string) string {
		item := proof.ProofItem{ID: "d", Kind: proof.KindDocs, Title: "Docs", SHA: shaHead, CreatedAt: bodyT0}
		if files != "" {
			item.Meta = meta(t, files)
		}
		body, err := RenderPRBody(PRBodyInput{Manifest: proof.Manifest{Items: []proof.ProofItem{item}}, Texts: map[string]string{"d": text}})
		if err != nil {
			t.Fatal(err)
		}
		_, after, _ := strings.Cut(body, "## Docs\n\n")
		before, _, _ := strings.Cut(after, "\n\n"+PRBodyMarker)
		return before
	}
	if got, want := docs("# No docs impact\n\n- No docs mention the changed code.\n\n## README\n\n- README.md covers user features only, so it is still right.\n", ""),
		"- No docs mention the changed code.\n\n**README**\n\n- README.md covers user features only, so it is still right."; got != want {
		t.Errorf("docs dot points = %q, want %q", got, want)
	}
	if got, want := docs("README.md holds no prose on the cover wall.", ""), "README.md holds no prose on the cover wall."; got != want {
		t.Errorf("docs paragraph = %q, want %q", got, want)
	}
	if got, want := docs("", `{"files":[{"path":"README.md","summary":"Adds the cover wall."},{"path":"docs/perf.md"}]}`),
		"- `README.md`: Adds the cover wall.\n- `docs/perf.md`"; got != want {
		t.Errorf("docs files = %q, want %q", got, want)
	}
}
