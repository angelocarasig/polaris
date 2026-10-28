package delivery

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// longNote is a quality note of about n bytes: a findings summary, then
// a long violation listing, as ALE-10's audit registered.
func longNote(n int, line string) string {
	var b strings.Builder
	b.WriteString("Findings: 3 blocking, 412 minor.\n\n```\n")
	for b.Len() < n {
		b.WriteString(line)
	}
	b.WriteString("```\n\nEnd of listing.\n")
	return b.String()
}

func limitInput(t *testing.T, texts map[string]string) PRBodyInput {
	return PRBodyInput{
		OrderID:   "ALE-10",
		IssueKey:  "ALE-10",
		Title:     "Show login errors",
		Rationale: "The login screen swallowed errors. It now shows why sign-in failed.",
		Manifest:  iosManifest(t),
		Texts:     texts,
		NotesDir:  ".polaris/state/proof/ALE-10",
		IssuePage: "http://localhost:3000/issues/ALE-10",
	}
}

// TestRenderPRBodyFitsGitHubsLimit is ALE-10: its quality note listed every
// violation, 115,593 characters, and GitHub refused the 116,221-character
// body. The body now always fits MaxPRBodyBytes: the oversized note keeps
// its head and ends with a line saying how much was cut and where the full
// notes are. The summary, the tests table, the docs that fit and every
// attachment stay whole.
func TestRenderPRBodyFitsGitHubsLimit(t *testing.T) {
	note := longNote(120_000, "Sources/Reader/Zoom.swift:12: comment explains what, not why\n")
	in := limitInput(t, map[string]string{"q1": note})
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	md := body.Markdown
	if len(md) > MaxPRBodyBytes {
		t.Fatalf("body is %d bytes, want at most %d", len(md), MaxPRBodyBytes)
	}
	for _, want := range []string{
		"## Summary\n\nThe login screen swallowed errors.",
		"| 41 | 0 | 1 | 12.3s | 81.2% (+0.5) |",
		"- `docs/login.md`: Documents the error states",
		"## Quality review", "Findings: 3 blocking, 412 minor.",
		".polaris/state/proof/ALE-10/q1.md", "http://localhost:3000/issues/ALE-10",
		PRBodyMarker,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("body lacks %q", want)
		}
	}
	if !strings.Contains(md, "characters of this note were cut to fit GitHub's limit") {
		t.Errorf("body has no truncation line:\n%s", md[len(md)-1500:])
	}
	if strings.Contains(md, "End of listing.") {
		t.Error("the note's tail was kept")
	}
	if strings.Count(md, "```")%2 != 0 {
		t.Error("the cut left a code fence open")
	}
	full, err := RenderPRBody(limitInput(t, map[string]string{"q1": "short"}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(body.Attachments, full.Attachments) {
		t.Errorf("attachments = %v, want them all: %v", body.Attachments, full.Attachments)
	}
}

// TestRenderPRBodySharesTheLimitBetweenNotes: a docs note that fits its
// share stays whole while a long quality note is cut; multi-byte text is
// counted in bytes, as GitHub's limit is never more than that, and cut on
// a character boundary.
func TestRenderPRBodySharesTheLimitBetweenNotes(t *testing.T) {
	m := iosManifest(t)
	for i := range m.Items {
		if m.Items[i].ID == "d1" {
			m.Items[i].Meta = nil // its text, not a file list, is shown
		}
	}
	docs := strings.Repeat("Documented the error states.\n", 300)
	in := limitInput(t, map[string]string{"d1": docs, "q1": longNote(90_000, "Zoom.swift: ключ «зум» — комментарий 🔍\n")})
	in.Manifest = m
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(body.Markdown) > MaxPRBodyBytes || !utf8.ValidString(body.Markdown) {
		t.Fatalf("body is %d bytes (valid UTF-8: %v), want at most %d", len(body.Markdown), utf8.ValidString(body.Markdown), MaxPRBodyBytes)
	}
	if !strings.Contains(body.Markdown, strings.TrimSpace(docs)) {
		t.Error("the docs note, within its share, was cut")
	}
	if strings.Count(body.Markdown, "were cut to fit GitHub's limit") != 1 {
		t.Error("want exactly the quality section cut")
	}
}

// TestRenderPRBodyUnderTheLimitIsUnchanged: a body that fits is rendered
// exactly as before, with no truncation line (the golden tests pin the
// rest).
func TestRenderPRBodyUnderTheLimitIsUnchanged(t *testing.T) {
	in := limitInput(t, map[string]string{"q1": longNote(20_000, "a finding\n")})
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body.Markdown, "cut to fit") || !strings.Contains(body.Markdown, "End of listing.") {
		t.Fatal("a body under the limit was cut")
	}
}

// TestRenderPRBodyRefusesWhatCannotBeCut: when the parts never cut (here
// the summary) alone pass the limit, rendering fails with
// ErrPRBodyTooLong, which publish_pr treats as final, not retried.
func TestRenderPRBodyRefusesWhatCannotBeCut(t *testing.T) {
	in := limitInput(t, nil)
	in.Rationale = strings.Repeat("A very long summary. ", 4000)
	_, err := RenderPRBody(in)
	if !errors.Is(err, ErrPRBodyTooLong) {
		t.Fatalf("render = %v, want ErrPRBodyTooLong", err)
	}
}
