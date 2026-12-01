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
		{"wide strip across two columns", 1092, 782, wideColumn, ImageHeight, 400, 286},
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
}

func TestBadges(t *testing.T) {
	tests := []struct{ got, want string }{
		{badge("Minor difference", colorBlue, "Minor difference"), `<img src="https://img.shields.io/badge/Minor%20difference-0969da" alt="Minor difference">`},
		{badge("1519", colorGreen, "1519 passed"), `<img src="https://img.shields.io/badge/1519-2ea043" alt="1519 passed">`},
		{badgeURL("Long-strip_ok", colorGrey), "https://img.shields.io/badge/Long--strip__ok-6e7781"},
		{resultCell(proof.ResultIdentical, ""), `<img src="https://img.shields.io/badge/Identical-2ea043" alt="Identical">`},
		{resultCell(proof.ResultBroken, "The <b> tag & `code`"), `<img src="https://img.shields.io/badge/Broken-cf222e" alt="Broken"><br><br>The &lt;b&gt; tag &amp; <code>code</code>`},
		{resultCell("", "Only a note."), "Only a note."},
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
// fields on rows of their own, in plain words, with the caption as the
// result's note; a wide shot with no main counterpart spans both image
// columns.
func TestScreenshotsWithoutMetadata(t *testing.T) {
	in := ale1Input(t)
	in.Manifest.Items = append(in.Manifest.Items,
		proof.ProofItem{ID: "x1", Kind: proof.KindScreenshot, Title: "reader.main.page-failed", Caption: "The retry button shows.", File: "x1.png", SHA: shaPilot, Stage: "pilot", CreatedAt: bodyT0.Add(time.Hour)},
		proof.ProofItem{ID: "x2", Kind: proof.KindScreenshot, Title: "Long strip, joined", File: "x2.png", SHA: shaPilot, Stage: "pilot", CreatedAt: bodyT0.Add(time.Hour)},
	)
	in.Media["x1.png"] = Media{URL: "https://example.com/x1", Width: 440, Height: 956}
	in.Media["x2.png"] = Media{URL: "https://example.com/x2", Width: 1092, Height: 782}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<tr><td colspan="4"><b>Other screens</b></td></tr>`,
		`<tr><td>Page failed</td><td></td><td><img src="https://example.com/x1" alt="The retry button shows." width="184" height="400"></td><td>The retry button shows.</td></tr>`,
		`<tr><td>Long strip, joined</td><td colspan="2" align="center"><img src="https://example.com/x2" alt="Long strip, joined on the branch" width="400" height="286"></td><td></td></tr>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s", want)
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
