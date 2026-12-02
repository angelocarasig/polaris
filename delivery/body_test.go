package delivery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/commitmsg"
	"github.com/angelocarasig/polaris/proof"
)

var bodyT0 = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

// meta decodes a JSON object the way the manifest stores Meta, so numbers
// and nulls arrive as they do in production.
func meta(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	return m
}

// The commits of the ALE-1 fixture: the base on main, three commits in
// the PR, and one a rebase left behind.
const (
	shaBase   = "65f2c6d1b29192673d8070a1b096c1503351b583"
	shaPilot  = "05590320029be050d9451cb7f50b4d5e5b91f74e"
	shaHead   = "c2d1d9d9e7b93a7b52983631f82ce39d1e43e72d"
	shaTests  = "773ec1a25988f085bc829678e8053a1d1e1f462c"
	shaStale  = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	ale1Repo  = "aletheia-ios/aletheia"
	ale1PR    = 1
	assetBase = "https://github.com/user-attachments/assets/"
)

// ale1Proof builds proof shaped like ALE-1's: a demo, screenshot pairs in
// two groups, a long-strip sequence, unit, UI and in-app tests, two perf
// metrics with an Instruments pair, a docs note and a quality note, plus
// an interim round each
// later run superseded.
type ale1Proof struct {
	t     *testing.T
	items []proof.ProofItem
	media map[string]Media
	n     int
}

func (p *ale1Proof) add(item proof.ProofItem, media *Media) {
	p.n++
	item.ID = fmt.Sprintf("p-%02d", p.n)
	if item.File == "" {
		item.File = item.ID + ".md"
	}
	if item.Stage == "" {
		// An agent's proof is stamped with its skill.
		item.Stage = map[proof.Kind]string{proof.KindVideo: "pilot", proof.KindScreenshot: "pilot", proof.KindTests: "test",
			proof.KindPerf: "profile", proof.KindDocs: "scribe", proof.KindQuality: "audit"}[item.Kind]
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = bodyT0.Add(time.Duration(p.n) * time.Minute)
	}
	p.items = append(p.items, item)
	if media != nil {
		m := *media
		if m.URL == "" {
			m.URL = fmt.Sprintf("%s%08d-0000-4000-8000-%012d", assetBase, p.n, p.n)
		}
		p.media[item.File] = m
	}
}

func (p *ale1Proof) shot(title string, shotMeta string, sha string) {
	p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: title, File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: sha,
		Meta: meta(p.t, shotMeta)}, &Media{Width: 440, Height: 956})
}

func ale1Input(t *testing.T) PRBodyInput {
	p := &ale1Proof{t: t, media: map[string]Media{}}
	// The interim run, at a commit the later run replaced.
	p.add(proof.ProofItem{Kind: proof.KindVideo, Title: "Interim demo", File: "p-01.mp4", SHA: shaStale}, &Media{})
	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Tests: 1400 passed, 3 failed", SHA: shaStale,
		Meta: meta(t, `{"passed":1400,"failed":3,"skipped":8}`)}, nil)

	p.add(proof.ProofItem{Kind: proof.KindVideo, Title: "Long strip on main (4x time-lapse)", File: "p-03.mp4", SHA: shaPilot,
		Caption: "Main 65f2c6d1, the same route as the branch recording, for comparison: same separators, same positions."}, &Media{})
	p.shot("reader.main.loading", `{"screen":"Loading","group":"Reader","side":"main","commit":"`+shaBase+`"}`, shaPilot)
	p.shot("reader.main.loading", `{"screen":"Loading","group":"Reader","side":"branch","result":"minor-difference","note":"The loading shimmer is at another point in its animation."}`, shaPilot)
	p.shot("reader.main.overlay-shown", `{"screen":"Overlay shown","group":"Reader","side":"main"}`, shaPilot)
	p.shot("reader.main.overlay-shown", `{"screen":"Overlay shown","group":"Reader","side":"branch","result":"identical"}`, shaPilot)
	p.shot("reader.note", `{"screen":"Add a Note, before Save","group":"Reader","side":"main"}`, shaPilot)
	p.shot("reader.note", `{"screen":"Add a Note, before Save","group":"Reader","side":"branch","result":"existing-bug","note":"Same on both, but after Save the note is lost on both builds."}`, shaPilot)
	p.shot("separator.up-next", `{"screen":"Up next","group":"Chapter separator","side":"main"}`, shaPilot)
	p.shot("separator.up-next", `{"screen":"Up next","group":"Chapter separator","side":"branch","result":"identical"}`, shaPilot)
	p.shot("separator.loading", `{"screen":"Loading","group":"Chapter separator","side":"main"}`, shaPilot)
	p.shot("separator.loading", `{"screen":"Loading","group":"Chapter separator","side":"branch","result":"minor-difference","note":"Only the spinner's position differs."}`, shaPilot)
	for step, alt := range []string{"Chapter 8 to 9, settled", "Chapter 8 to 9, 3 seconds later", "Chapter 8 to 9, after one drag"} {
		p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "strip-8-9", Caption: alt, File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: shaPilot,
			Meta: meta(t, fmt.Sprintf(`{"screen":"Chapter 8 to 9","group":"Long strip","step":%d}`, step+1))}, &Media{Width: 440, Height: 956})
	}
	p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "strip-9-8", File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: shaPilot,
		Meta: meta(t, `{"screen":"Chapter 9 back to 8","group":"Long strip","step":1}`)}, &Media{Width: 440, Height: 956})
	p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "strip-9-8", File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: shaPilot,
		Meta: meta(t, `{"screen":"Chapter 9 back to 8","group":"Long strip","step":2,"result":"works","note":"Scrolling back into chapter 8, the separator reads \"Back to Chapter 8\", as on main."}`)}, &Media{Width: 440, Height: 956})

	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Tests: 1519 passed, 0 failed, 8 skipped", SHA: shaTests,
		Meta: meta(t, `{"runner":"xcresult","passed":1519,"failed":0,"skipped":8,"duration_s":94.93,"coverage_pct":27.12,"failures":[]}`)}, nil)
	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Reader UI tests", SHA: shaPilot, Stage: "pilot",
		Meta: meta(t, "{\"group\":\"ui\",\"name\":\"`ScreenMapReader*`\",\"passed\":52,\"failed\":0,\"note\":\"Compared with main; flaky and state-bound tests rerun\"}")}, nil)
	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Incognito UI test", SHA: shaPilot, Stage: "pilot",
		Meta: meta(t, "{\"group\":\"ui\",\"name\":\"`ScreenMapAppIncognito`\",\"passed\":1,\"failed\":0}")}, nil)
	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Long-strip frames", SHA: shaPilot, Stage: "pilot",
		Meta: meta(t, `{"group":"app","check":"pass","note":"Every settle's page and separator frames read twice, 3 s apart with no input, and pixel-compared across builds"}`)}, nil)
	p.add(proof.ProofItem{Kind: proof.KindTests, Title: "Add a Note save", SHA: shaPilot, Stage: "pilot",
		Meta: meta(t, `{"check":"fail","note":"Note is NULL after Save on main and on the branch. Pre-existing, not fixed here"}`)}, nil)

	p.add(proof.ProofItem{Kind: proof.KindPerf, Title: "Performance: reader", SHA: shaHead,
		Meta: meta(t, `{"base_sha":"`+shaBase+`","statistic":"Slowest 5% of frames (p95)","regressions":1,"metrics":[`+
			`{"name":"Reader Scroll p95 (ms, lower is better)","unit":"ms","better":"lower","runs":7,"threshold_pct":10,"base":532.8499999999999,"head":533.1,"base_iqr":[532.6,533.2],"head_iqr":[532.8,533.4],"base_range":[531,535],"head_range":[531,536],"change_pct":0.05,"verdict":"no measurable difference"},`+
			`{"name":"Reader First Page p95 (ms, lower is better)","unit":"ms","better":"lower","runs":7,"threshold_pct":10,"base":484.2,"head":536.4,"base_iqr":[461.3,518.4],"head_iqr":[497.1,551.2],"base_range":[450,530],"head_range":[480,560],"change_pct":10.78,"verdict":"regressed"}]}`)}, nil)

	// The profiler's Instruments windows for one screen, base and head.
	p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "trace-scroll-main", Caption: "Time Profiler on main: steady CPU while scrolling",
		File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: shaHead, Stage: "profile",
		Meta: meta(t, `{"screen":"Reader scroll, 20 s","group":"Time Profiler","side":"main","section":"performance","commit":"`+shaBase+`"}`)},
		&Media{Width: 1600, Height: 1000})
	p.add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "trace-scroll-branch", File: fmt.Sprintf("p-%02d.png", p.n+1), SHA: shaHead, Stage: "profile",
		Meta: meta(t, `{"screen":"Reader scroll, 20 s","group":"Time Profiler","side":"branch","section":"performance","result":"identical","note":"The same CPU shape, with image decoding on top on both."}`)},
		&Media{Width: 1600, Height: 1000})

	p.add(proof.ProofItem{Kind: proof.KindDocs, Title: "No docs impact", SHA: shaHead, Meta: meta(t, `{"files":[]}`)}, nil)
	docsID := p.items[len(p.items)-1].ID
	p.add(proof.ProofItem{Kind: proof.KindQuality, Title: "Perf review (pilot-1, round 2)", SHA: shaHead}, nil)
	noteID := p.items[len(p.items)-1].ID

	return PRBodyInput{
		IssueKey:    "ALE-1",
		Title:       "Refactor of the reader module in entirety",
		IssueURL:    "https://linear.app/aletheia-reader/issue/ALE-1/refactor-of-the-reader-module-in-entirety",
		Rationale:   "Refactors the reader module end to end around SOLID principles with minimal comments, keeping every existing reader behaviour intact while making the code easier to extend and test.",
		Manifest:    proof.Manifest{OrderID: "ALE-1", Items: p.items},
		StageStarts: proof.StageStarts{"pilot": bodyT0.Add(150 * time.Second)},
		Texts: map[string]string{
			docsID: "# No docs impact\n\n- No docs or comments name the moved code.\n- README.md describes the reader from a user's view only, so it is still right.\n",
			noteID: "# Reader first page is flagged as slower, but it's probably noise\n\n" +
				"- It measured 11% slower than main \u2014 532.8499999999999 ms against WU3's baseline.\n" +
				"- The before and after runs overlap, and the machine was busy at the time.\n" +
				"- The first-page code does the same work as before (see `.polaris/state/proof/ALE-1/perf.md`).\n" +
				"## What to do\n" +
				"- Measure it again against a stable page source before merging \u2705\n",
		},
		Repo:       ale1Repo,
		PRNumber:   ale1PR,
		BaseBranch: "main",
		BaseSHA:    shaBase,
		Commits: map[string]Commit{
			shaBase:  {SHA: shaBase},
			shaPilot: {SHA: shaPilot, InPR: true},
			shaHead:  {SHA: shaHead, InPR: true},
			shaTests: {SHA: shaTests, InPR: true},
		},
		Media: p.media,
	}
}

// TestRenderPRBodyALE1Golden renders proof shaped like ALE-1's, the body
// its reviewer approved, and compares it with testdata/pr_body_ale1.md.
func TestRenderPRBodyALE1Golden(t *testing.T) {
	body, err := RenderPRBody(ale1Input(t))
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	golden := filepath.Join("testdata", "pr_body_ale1.md")
	if *updateGolden {
		if err := os.WriteFile(golden, []byte(body), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if body != string(want) {
		t.Errorf("body mismatch\n--- got ---\n%s\n--- want ---\n%s", body, want)
	}
}

// TestRenderPRBodyFollowsTheApprovedShape pins the rules the ALE-1 review
// set, on the fixture: one-word headings in order, no footer but the
// marker, ASCII only, nothing Polaris-internal, only current proof, and
// rounded numbers.
func TestRenderPRBodyFollowsTheApprovedShape(t *testing.T) {
	body, err := RenderPRBody(ale1Input(t))
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	var headings []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "#") {
			headings = append(headings, line)
		}
	}
	want := []string{"## Summary", "## Ticket", "## Demo", "## Screenshots", "## Tests", "## Performance", "## Docs", "## Notes"}
	if strings.Join(headings, "|") != strings.Join(want, "|") {
		t.Errorf("headings = %q, want %q", headings, want)
	}
	if !strings.HasSuffix(body, "\n\n"+PRBodyMarker+"\n") || strings.Count(body, PRBodyMarker) != 1 {
		t.Error("the body does not end with its marker alone")
	}
	for _, banned := range []string{"\n---", "Fixes ALE-1", "Review round", "pilot-1", "round 2", "WU3", ".polaris", "1111111", "Interim", "1400", "532.8499", "Quality review"} {
		if strings.Contains(body, banned) {
			t.Errorf("body contains %q", banned)
		}
	}
	for _, needle := range []string{
		"| Reader first page | 484 ms | 536 ms | +11% | " + badge("Slower, but within noise", colorAmber, "Slower, but within noise") + " (see Notes) |",
		"| Reader scroll | 533 ms | 533 ms | 0% | " + badge("No change", colorGrey, "No change") + " |",
		"**Reader first page is flagged as slower, but it's probably noise**",
		"**What to do**",
		"- It measured 11% slower than main - 533 ms against baseline.",
		"## Performance\n\n<details>\n<summary>Show the Instruments traces</summary>\n\n<table>\n",
		"</details>\n\n| Measure (lower is better) |",
		`<img src="` + assetBase + `00000025-0000-4000-8000-000000000025" alt="Time Profiler on main: steady CPU while scrolling" width="800">`,
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("body lacks %q", needle)
		}
	}
}

// TestRenderedPRBodyIsASCII fails on any non-ASCII byte in a rendered body,
// whatever the agents wrote.
func TestRenderedPRBodyIsASCII(t *testing.T) {
	in := ale1Input(t)
	in.Rationale = "Fixes the reader \u2014 no more \u201cjumps\u201d \u2192 smooth \u00b7 \u2713 caf\u00e9 \U0001f680"
	for i := range in.Manifest.Items {
		in.Manifest.Items[i].Caption += " \u2026 \u00d72"
	}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	for i := 0; i < len(body); i++ {
		if body[i] >= 0x80 {
			start := max(0, i-40)
			t.Fatalf("byte %d is 0x%x, not ASCII, near %q", i, body[i], body[start:min(len(body), i+40)])
		}
	}
	if !strings.Contains(body, `Fixes the reader - no more "jumps" to smooth - Pass cafe`) {
		t.Errorf("symbols were not turned into words:\n%s", body[:300])
	}
}

func TestRenderPRBodyEmpty(t *testing.T) {
	body, err := RenderPRBody(PRBodyInput{Title: "Tidy logging"})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	want := "## Summary\n\nTidy logging\n\n## Ticket\n\n- **Issue:**\n- **Related links:**\n- **Other PRs:**\n\n" + PRBodyMarker + "\n"
	if body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

func TestRenderPRBodyCustomTemplate(t *testing.T) {
	in := ale1Input(t)
	in.Template = "# Review me\n\n{{.Summary}}{{.Screenshots}}"
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if !strings.HasPrefix(body, "# Review me\n\n## Summary\n\nRefactors") {
		t.Errorf("template layout not used:\n%s", body[:200])
	}
	if strings.Contains(body, "## Demo") || !strings.Contains(body, "## Screenshots") {
		t.Error("template layout not followed")
	}
	if !strings.HasSuffix(body, "</details>\n\n"+PRBodyMarker+"\n") {
		t.Errorf("marker not appended:\n%s", body[len(body)-200:])
	}
	in.Template = "{{.Summary}}" + PRBodyMarker + "{{.Notes}}"
	if body, err = RenderPRBody(in); err != nil || strings.Count(body, PRBodyMarker) != 1 || !strings.HasSuffix(body, PRBodyMarker+"\n") {
		t.Errorf("a template's own marker = %v:\n%s", err, body)
	}
}

func TestRenderPRBodyBadTemplate(t *testing.T) {
	for _, tmpl := range []string{"{{.Summary", "{{.Footer}}", "{{.Quality}}"} {
		if _, err := RenderPRBody(PRBodyInput{Template: tmpl}); err == nil {
			t.Errorf("template %q: want error", tmpl)
		}
	}
}

// TestRenderedBodiesHaveNoAIMentions checks that nothing Polaris writes into a
// PR body or workpad mentions AI: the rendered body, the golden files, and
// the workpads. The polaris markers don't match the list.
func TestRenderedBodiesHaveNoAIMentions(t *testing.T) {
	body, err := RenderPRBody(ale1Input(t))
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	texts := map[string]string{"rendered": body}
	goldens, err := filepath.Glob(filepath.Join("testdata", "*.md"))
	if err != nil || len(goldens) == 0 {
		t.Fatalf("glob goldens: %v (%d files)", err, len(goldens))
	}
	for _, path := range goldens {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		texts[path] = string(data)
	}
	for name, text := range texts {
		if found := commitmsg.Mentions(text); len(found) > 0 {
			t.Errorf("%s mentions %q", name, found)
		}
	}
}

func TestRenderPRBodySkipsUnsafeFileNames(t *testing.T) {
	items := []proof.ProofItem{
		{ID: "s1", Kind: proof.KindScreenshot, Title: "Evil", File: "x.png) ![y](../../secret", SHA: "abc1234", CreatedAt: bodyT0},
		{ID: "v1", Kind: proof.KindVideo, Title: "Hash", File: "demo#alt.mp4", SHA: "abc1234", CreatedAt: bodyT0},
	}
	media := map[string]Media{items[0].File: {URL: "https://example.com/a"}, items[1].File: {URL: "https://example.com/b"}}
	body, err := RenderPRBody(PRBodyInput{Manifest: proof.Manifest{Items: items}, Media: media})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if strings.Contains(body, "example.com") {
		t.Errorf("unsafe file names reached the body:\n%s", body)
	}
	if files := MediaFiles(proof.Manifest{Items: items}, nil); len(files) != 0 {
		t.Errorf("MediaFiles = %v, want none", files)
	}
}

// TestMediaFilesAreTheCurrentOnes lists the newest demo and the current
// screenshots, never a superseded run's.
func TestMediaFilesAreTheCurrentOnes(t *testing.T) {
	in := ale1Input(t)
	files := MediaFiles(in.Manifest, in.StageStarts)
	if len(files) == 0 || files[0].File != "p-03.mp4" {
		t.Fatalf("MediaFiles = %v, want the current demo first", files)
	}
	for _, f := range files {
		if f.File == "p-01.mp4" {
			t.Fatalf("MediaFiles lists the superseded demo: %v", files)
		}
	}
	if got, want := len(files), 1+10+5+2; got != want {
		t.Fatalf("MediaFiles = %d files, want %d", got, want)
	}
}

// TestReferencedSHAsAreTheCurrentProofs lists the base, each current
// item's commit, the screenshots' build commits and the perf base, never a
// superseded item's commit.
func TestReferencedSHAsAreTheCurrentProofs(t *testing.T) {
	in := ale1Input(t)
	got := strings.Join(ReferencedSHAs(in.Manifest, in.StageStarts, in.Texts, in.BaseSHA), " ")
	for _, sha := range []string{shaBase, shaPilot, shaHead, shaTests} {
		if !strings.Contains(got, sha) {
			t.Errorf("ReferencedSHAs lacks %s: %s", sha, got)
		}
	}
	if strings.Contains(got, shaStale) {
		t.Errorf("ReferencedSHAs lists the superseded commit: %s", got)
	}
}
