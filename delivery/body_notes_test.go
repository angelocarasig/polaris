package delivery

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/proof"
)

// qualityNotes builds a manifest of quality notes, one per text, titled
// "note <i>", files q<i>.md, and their texts by ID.
func qualityNotes(texts ...string) (proof.Manifest, map[string]string) {
	m := proof.Manifest{OrderID: "ALE-10"}
	byID := map[string]string{}
	for i, text := range texts {
		id := fmt.Sprintf("q%d", i+1)
		m.Items = append(m.Items, proof.ProofItem{
			ID: id, Kind: proof.KindQuality, Title: fmt.Sprintf("note %d", i+1), File: id + ".md",
			SHA: "5c28b74a", Stage: "test", CreatedAt: bodyT0.Add(time.Duration(i) * time.Minute),
		})
		byID[id] = text
	}
	return m, byID
}

func listing(n int, line string) string {
	return strings.Repeat(line, n/len(line)+1)[:n]
}

func noteInput(m proof.Manifest, texts map[string]string) PRBodyInput {
	return PRBodyInput{
		OrderID: "ALE-10", IssueKey: "ALE-10", Title: "Lint the reader",
		Rationale: "Adds swift-format lint and a no-comments check to the pre-push hook.",
		Manifest:  m, Texts: texts,
		NotesDir: ".polaris/state/proof/ALE-10", IssuePage: "http://localhost:3000/issues/ALE-10",
	}
}

// TestRenderPRBodyCutsEachNoteFairly is ALE-10's real shape: eight
// quality notes, short verdicts and counts beside two long listings, about
// 115 KB in all. Every note keeps its title line; the short ones stay
// whole; only the long ones shrink, each to its own head and its own
// truncation line naming its own file; the body fits the limit.
func TestRenderPRBodyCutsEachNoteFairly(t *testing.T) {
	short := []string{
		"# counts at 5c28b74a\nlint: 2093 findings in 250 files\nno-comments: 272 lines in 97 files, 272 MARK, 0 other\n",
		"# live hook at 5c28b74a\n M README.md\npre-push ran in 3.4s on 100 files\n",
		"Repo-wide counts: 2093 lint findings, 272 MARK comments.\n",
		"Verdict: the hook blocks new violations and lets the old ones through.\n",
	}
	lint := "```\n" + listing(62_000, "Sources/Reader/Zoom.swift:12:5: warning: [OrderedImports] sort import statements\n") + "\n```\n"
	comments := "```\n" + listing(41_000, "Sources/Library/Shelf.swift:88: // MARK: - Layout\n") + "\n```\n"
	m, texts := qualityNotes(short[0], short[1], lint, comments, short[2], listing(7_000, "nc: Sources/A.swift:1\n"), short[3], listing(4_000, "lint: Sources/B.swift:2\n"))

	body, err := RenderPRBody(noteInput(m, texts))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	md := body.Markdown
	if len(md) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes, want at most %d", len(md), MaxPRBodyBytes)
	}
	for i := 1; i <= 8; i++ {
		if !strings.Contains(md, fmt.Sprintf("**note %d**", i)) {
			t.Errorf("note %d's title line is missing", i)
		}
	}
	for i, text := range short {
		if !strings.Contains(md, strings.TrimSpace(text)) {
			t.Errorf("short note %d was cut:\n%s", i+1, text)
		}
	}
	for _, cut := range []string{"q3.md", "q4.md"} {
		if !strings.Contains(md, "The full note: `.polaris/state/proof/ALE-10/"+cut+"`") {
			t.Errorf("no truncation line names %s", cut)
		}
	}
	if n := strings.Count(md, "characters of this note were cut"); n < 2 {
		t.Errorf("%d notes cut, want at least the two long listings", n)
	}
	// Each long listing keeps a real head, not just its first line.
	for _, head := range []string{"Zoom.swift:12:5: warning", "Shelf.swift:88"} {
		if strings.Count(md, head) < 50 {
			t.Errorf("listing %q kept %d lines, want a fair share", head, strings.Count(md, head))
		}
	}
}

// TestRenderPRBodyClosesWhatItCuts closes every construct a cut leaves
// open before its truncation line and the footer: backtick and tilde
// fences of any length (a shorter or other fence inside does not close
// them) and <details>.
func TestRenderPRBodyClosesWhatItCuts(t *testing.T) {
	tilde := "<details><summary>Lint</summary>\n\n~~~~text\n```\nnot a close\n" + listing(80_000, "warning: line\n")
	backticks := "`````\n````\n" + listing(80_000, "MARK: line\n")
	m, texts := qualityNotes(tilde, backticks)
	body, err := RenderPRBody(noteInput(m, texts))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	md := body.Markdown
	if len(md) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes", len(md))
	}
	// Walk the body as a markdown reader would: every truncation line and
	// the footer must fall outside fences and <details>.
	fence, details := "", 0
	for _, line := range strings.Split(md, "\n") {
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
		if strings.Contains(line, "were cut to fit GitHub's limit") || strings.Contains(line, PRBodyMarker) {
			if details != 0 {
				t.Fatalf("%q lies inside an open <details>", line)
			}
		}
	}
	if fence != "" || details != 0 {
		t.Fatalf("the body ends inside fence %q, %d open <details>", fence, details)
	}
	if !strings.Contains(md, PRBodyMarker) {
		t.Fatal("the footer is missing")
	}
}

// TestRenderPRBodyCutsALongLineAtTheShare: a note that is one long line
// keeps most of its share, cut at a character, instead of falling back to
// its last newline and keeping almost nothing.
func TestRenderPRBodyCutsALongLineAtTheShare(t *testing.T) {
	m, texts := qualityNotes("Findings:\n" + strings.Repeat("é", 50_000))
	body, err := RenderPRBody(noteInput(m, texts))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(body.Markdown) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes", len(body.Markdown))
	}
	if kept := strings.Count(body.Markdown, "é"); kept < 20_000 {
		t.Fatalf("kept %d of 50,000 characters, want most of the note's share", kept)
	}
}

// TestRenderPRBodyLeavesRoomForUploadLinks: each attachment's link grows
// when gh uploads it, so fitting counts that growth: with many
// screenshots, the body plus the links' estimated growth fits the limit,
// and a measured growth (LinkGrowth) is honoured in its place.
func TestRenderPRBodyLeavesRoomForUploadLinks(t *testing.T) {
	m, texts := qualityNotes(listing(70_000, "warning: line\n"))
	for i := range 200 {
		m.Items = append(m.Items, proof.ProofItem{
			ID: fmt.Sprintf("s%d", i), Kind: proof.KindScreenshot, Title: fmt.Sprintf("Screen %d", i),
			File: fmt.Sprintf("s%d.png", i), SHA: "5c28b74a", CreatedAt: bodyT0,
		})
	}
	in := noteInput(m, texts)
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(body.Attachments) != 200 {
		t.Fatalf("attachments = %d, want all 200", len(body.Attachments))
	}
	growth := 0
	for _, name := range body.Attachments {
		growth += UploadLinkBytes - len(name)
	}
	if len(body.Markdown)+growth > MaxPRBodyBytes {
		t.Fatalf("body %d bytes + link growth %d = %d, want at most %d", len(body.Markdown), growth, len(body.Markdown)+growth, MaxPRBodyBytes)
	}

	in.LinkGrowth = 40_000
	measured, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("render with measured growth: %v", err)
	}
	if len(measured.Markdown)+in.LinkGrowth > MaxPRBodyBytes {
		t.Fatalf("body %d bytes + measured growth %d, want at most %d", len(measured.Markdown), in.LinkGrowth, MaxPRBodyBytes)
	}
}
