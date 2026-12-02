package delivery

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/proof"
)

// The commits of the ALE-4 fixture. The order was rebased onto a newer
// main (ale4Base) after its profiling, so the commits most perf was taken
// at (ale4Profiled, ale4Taught, ale4PreRebase) are in neither the PR nor
// its base; the original base (shaBase) is on main.
const (
	ale4Base      = "f043eea7f38e88f902c75205fc084939fe3d7b4e"
	ale4Head      = "a9036fc22f3123fdf6260edc0e83a7deeff4c3fe"
	ale4Early     = "f70c54c6c3dcc6ccf86dade8411b1c658737281b"
	ale4Profiled  = "1b15f551fdd9b572a795aa0339ff6d5cd35e753d"
	ale4Taught    = "7bff474078755a6baacfbcecc8ef1326c216d244"
	ale4PreRebase = "86ae673db470d7b4b42568f0b901a37c0379d007"
	ale4PR        = 2
)

// ale4Metric is one perf metric as bench.sh and polaris proof add store it.
func ale4Metric(name, unit string, base, head, change, threshold float64, verdict string) string {
	return fmt.Sprintf(`{"name":%q,"label":"","unit":%q,"better":"lower","runs":5,"threshold_pct":%v,"base":%v,"head":%v,`+
		`"base_iqr":[%v,%v],"head_iqr":[%v,%v],"change_pct":%v,"verdict":%q}`,
		name, unit, threshold, base, head, base*0.98, base*1.02, head*0.98, head*1.02, change, verdict)
}

// ale4Input builds proof shaped like ALE-4's manifest when PR #2 was
// opened: a tests run registered without meta, pilot sequences whose
// steps each name their own moment, perf spread over items that each
// measured other metrics, and a resolve note naming commits.
func ale4Input(t *testing.T) PRBodyInput {
	t.Helper()
	var items []proof.ProofItem
	media := map[string]Media{}
	add := func(item proof.ProofItem) {
		item.ID = fmt.Sprintf("p-%02d", len(items)+1)
		if item.File == "" {
			item.File = item.ID + ".md"
		}
		item.CreatedAt = bodyT0.Add(time.Duration(len(items)) * time.Minute)
		items = append(items, item)
	}
	perf := func(stage, sha, base string, metrics ...string) {
		add(proof.ProofItem{Kind: proof.KindPerf, Title: "Performance", SHA: sha, Stage: stage,
			Meta: meta(t, `{"base_sha":"`+base+`","statistic":"","metrics":[`+strings.Join(metrics, ",")+`]}`)})
	}
	shot := func(caption, metaJSON string) {
		file := fmt.Sprintf("p-%02d.png", len(items)+1)
		add(proof.ProofItem{Kind: proof.KindScreenshot, Title: "shot", Caption: caption, File: file, SHA: ale4Head, Stage: "pilot",
			AgentID: "pilot-4", Meta: meta(t, metaJSON)})
		media[file] = Media{URL: assetBase + strings.TrimSuffix(file, ".png"), Width: 440, Height: 956}
	}

	// The first profile, at an early commit, re-measured in full later.
	perf("profile", ale4Early, shaBase,
		ale4Metric("idle-cpu-source-home-hero-scrolled-away", "%", 5.73, 0.75, -86.91, 25, proof.PerfImproved),
		ale4Metric("idle-cpu-home", "%", 23.29, 4.89, -79, 25, proof.PerfImproved))
	perf("tutor", ale4Early, shaBase, ale4Metric("idle-cpu-source-home-hero", "%", 80, 0.8, -99, 10, proof.PerfImproved))
	// The full profile the PR body dropped: every metric, the memory
	// regression among them.
	perf("profile", ale4Profiled, shaBase,
		ale4Metric("idle-cpu-src-hero", "%", 82.59, 0.8, -99.03, 25, proof.PerfImproved),
		ale4Metric("idle-cpu-src-scrolled", "%", 5.54, 0.75, -86.46, 25, proof.PerfImproved),
		ale4Metric("idle-cpu-home", "%", 23.18, 4.14, -82.14, 25, proof.PerfImproved),
		ale4Metric("idle-cpu-library", "%", 4.39, 0.55, -87.47, 25, proof.PerfImproved),
		ale4Metric("mem-footprint-src-hero", "MB", 206, 258, 25.24, 25, proof.PerfRegressed),
		ale4Metric("render-path-cpu-src-hero", "%", 140.99, 18.09, -87.17, 25, proof.PerfImproved),
		ale4Metric("idle-cpu-library-pending-shimmers", "%", 11.92, 7.53, -36.83, 25, proof.PerfImproved))
	perf("tutor", ale4Taught, shaBase, ale4Metric("idle-cpu-source-home-hero", "%", 79.69, 0.7, -99.12, 10, proof.PerfImproved))

	add(proof.ProofItem{Kind: proof.KindTests, Title: "Tests: 1475 passed, 0 failed, 8 skipped", SHA: ale4PreRebase, Stage: "test",
		Meta: meta(t, `{"passed":1475,"failed":0,"skipped":8}`)})
	add(proof.ProofItem{Kind: proof.KindQuality, Title: "Resolve: rebased onto main, 2 conflicts resolved", SHA: ale4Head, Stage: "resolve"})
	noteID := items[len(items)-1].ID
	// As tester-4 registered it: no meta at all.
	add(proof.ProofItem{Kind: proof.KindTests, Title: "Tests: 1550 passed, 0 failed", SHA: ale4Head, Stage: "test"})
	// The check across the rebase: other metrics, no labels.
	perf("profile", ale4Head, ale4PreRebase,
		ale4Metric("idle-cpu-home-rebase", "%", 4.35, 4.54, 4.37, 25, proof.PerfWorseWithinThreshold),
		ale4Metric("idle-cpu-library-rebase", "%", 0.5, 0.4, -20, 25, proof.PerfNoMeasurableDifference))

	shot("Before a 2 s Details push", `{"group":"Cover wall: push and pop, 2 s","screen":"Before a 2 s Details push","step":1}`)
	shot("After the 2 s push and pop", `{"group":"Cover wall: push and pop, 2 s","screen":"After the 2 s push and pop","step":2,"result":"works","note":"The wall resumes in place with no blank edge."}`)
	shot("", `{"group":"Cover wall: drift and scroll back","screen":"Wall 4 s after load","step":1}`)
	shot("", `{"group":"Cover wall: drift and scroll back","screen":"Hero back after about 15 s scrolled away","step":2,"result":"works","note":"The wall drifts about one cover per 4 s."}`)

	return PRBodyInput{
		IssueKey: "ALE-4", Title: "User reports of high thermals while using the app",
		Manifest: proof.Manifest{OrderID: "ALE-4", Items: items},
		Texts: map[string]string{
			noteID: "## Rebase onto main\n\nBase `f043eea7` (refactor: split the reader module); 35 commits replayed, 34 kept.\n\n" +
				"Skipped: `040b1264` test: give the feature map its start. Its patch is already upstream.\n",
		},
		Repo: ale1Repo, PRNumber: ale4PR, BaseBranch: "main", BaseSHA: ale4Base,
		Commits: map[string]Commit{
			ale4Base: {SHA: ale4Base},
			shaBase:  {SHA: shaBase},
			ale4Head: {SHA: ale4Head, InPR: true},
		},
		Media: media,
	}
}

func renderALE4(t *testing.T) string {
	t.Helper()
	body, err := RenderPRBody(ale4Input(t))
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	return body
}

// TestALE4TestsCountsFromTitle shows the counts of a run registered
// without meta, as tester-4's last run was, from its title.
func TestALE4TestsCountsFromTitle(t *testing.T) {
	body := renderALE4(t)
	want := `<tr><td>Full suite</td><td><img src="https://img.shields.io/badge/1550-2ea043" alt="1550 passed"></td>` +
		`<td><img src="https://img.shields.io/badge/0-cf222e" alt="0 failed"></td><td></td><td></td>` +
		`<td><a href="https://github.com/aletheia-ios/aletheia/pull/2/commits/` + ale4Head + `"><code>a9036fc</code></a></td></tr>`
	if !strings.Contains(body, want) {
		t.Errorf("tests table lacks\n%s\nin\n%s", want, body)
	}
	if strings.Contains(body, "1475") {
		t.Error("the superseded run before the rebase is shown")
	}
}

// TestALE4ReregisteredProofReplacesTheOld shows one Full suite row and one
// rebase note after both were registered again, as PR #2's refresh did:
// a test's latest run takes its row, and a note that names the one it
// replaces (proof.MetaReplaces) takes its place.
func TestALE4ReregisteredProofReplacesTheOld(t *testing.T) {
	in := ale4Input(t)
	var noteID string
	for _, item := range in.Manifest.Items {
		if item.Kind == proof.KindQuality {
			noteID = item.ID
		}
	}
	n := len(in.Manifest.Items)
	in.Manifest.Items = append(in.Manifest.Items,
		proof.ProofItem{ID: fmt.Sprintf("p-%02d", n+1), Kind: proof.KindQuality, Title: "Rebase onto main", SHA: ale4Head, Stage: "scribe",
			File: fmt.Sprintf("p-%02d.md", n+1), CreatedAt: bodyT0.Add(time.Duration(n) * time.Minute),
			Meta: meta(t, `{"replaces":"`+noteID+`"}`)},
		proof.ProofItem{ID: fmt.Sprintf("p-%02d", n+2), Kind: proof.KindTests, Title: "Tests: 1550 passed, 0 failed, 9 skipped", SHA: ale4Head, Stage: "test",
			CreatedAt: bodyT0.Add(time.Duration(n+1) * time.Minute),
			Meta:      meta(t, `{"group":"unit","name":"Full suite","passed":1550,"failed":0,"skipped":9}`)})
	in.Texts[fmt.Sprintf("p-%02d", n+1)] = "**Rebase onto main**\n\n- Base is `f043eea7`.\n"
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if got := strings.Count(body, "<td>Full suite</td>"); got != 1 {
		t.Errorf("Full suite rows = %d, want the latest run's alone", got)
	}
	if !strings.Contains(body, `alt="9 skipped"`) {
		t.Error("the Full suite row is not the latest run's")
	}
	if got := strings.Count(body, "**Rebase onto main**"); got != 1 {
		t.Errorf("rebase notes shown = %d, want the rewrite alone", got)
	}
	if strings.Contains(body, "Skipped: ") {
		t.Error("the replaced note's text is shown")
	}
}

// TestALE4ReplacedPerfLeavesTheTable drops a perf run a later item
// replaces, and the earlier runs it re-ran, as PR #2's duplicate source
// home row was.
func TestALE4ReplacedPerfLeavesTheTable(t *testing.T) {
	in := ale4Input(t)
	var tutor []any
	for _, item := range in.Manifest.Items {
		if item.Kind == proof.KindPerf && item.Stage == "tutor" {
			tutor = append(tutor, item.ID)
		}
	}
	last := tutor[len(tutor)-1]
	n := len(in.Manifest.Items)
	in.Manifest.Items = append(in.Manifest.Items, proof.ProofItem{ID: fmt.Sprintf("p-%02d", n+1), Kind: proof.KindQuality, Title: "Note",
		Stage: "drive", SHA: ale4Head, File: fmt.Sprintf("p-%02d.md", n+1), CreatedAt: bodyT0.Add(time.Hour),
		Meta: map[string]any{"replaces": []any{last}}})
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if strings.Contains(body, "| Idle CPU source home hero |") {
		t.Errorf("a replaced run, or one it re-ran, is in the table:\n%s", body)
	}
	if !strings.Contains(body, "| Idle CPU source hero |") {
		t.Error("the full profile's row is gone too")
	}
}

// TestALE4RegroupedPairsKeepTheSequences shows pilot-4's sequences after a
// later pilot re-registered only some pairs in a new group, as PR #2's
// regrouping did: a later agent replaces just the shots it re-registers.
func TestALE4RegroupedPairsKeepTheSequences(t *testing.T) {
	in := ale4Input(t)
	n := len(in.Manifest.Items)
	for i, side := range []string{"main", "branch"} {
		id := fmt.Sprintf("p-%02d", n+1+i)
		file := id + ".png"
		in.Manifest.Items = append(in.Manifest.Items, proof.ProofItem{ID: id, Kind: proof.KindScreenshot, Title: "shot", File: file,
			SHA: ale4Head, Stage: "pilot", AgentID: "pilot-5", CreatedAt: bodyT0.Add(time.Hour),
			Meta: meta(t, `{"group":"Home and Library","screen":"Library","side":"`+side+`","result":"identical"}`)})
		in.Media[file] = Media{URL: assetBase + id, Width: 440, Height: 956}
	}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if !strings.Contains(body, "<b>Home and Library</b>") {
		t.Errorf("the re-registered pair is not shown:\n%s", body)
	}
	if !strings.Contains(body, "Push and pop, 2 s") {
		t.Errorf("the earlier pilot's sequences are gone:\n%s", body)
	}
}

// TestALE4SummaryNoteIsTheSummary takes the Summary from the driver's
// summary note, not the rationale the order started from, and keeps that
// note out of Notes.
func TestALE4SummaryNoteIsTheSummary(t *testing.T) {
	in := ale4Input(t)
	in.Rationale = "Investigates why the app runs hot on users' devices."
	id := fmt.Sprintf("p-%02d", len(in.Manifest.Items)+1)
	in.Manifest.Items = append(in.Manifest.Items, proof.ProofItem{ID: id, Kind: proof.KindQuality, Title: "Summary", SHA: ale4Head,
		Stage: "drive", File: id + ".md", CreatedAt: bodyT0.Add(time.Hour), Meta: meta(t, `{"section":"summary"}`)})
	in.Texts[id] = "**Summary**\n\nThe cover wall on a source's home screen redrew every frame. It now moves in the render server and pauses when unseen.\n"
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	want := "## Summary\n\nThe cover wall on a source's home screen redrew every frame. It now moves in the render server and pauses when unseen.\n"
	if !strings.HasPrefix(body, want) {
		t.Errorf("body starts\n%.200s\nwant\n%s", body, want)
	}
	if strings.Contains(body, "Investigates why") {
		t.Error("the rationale is shown beside the summary note")
	}
	if strings.Contains(body, "**Summary**") {
		t.Error("the summary note is also shown in Notes")
	}
}

// TestALE4SequencesAreOneRowEach shows each sequence pilot-4 registered,
// a group whose steps each named their moment as the screen, as one row:
// the group as the label, every step's image in its column with its
// moment as the alt text, and the last step's verdict.
func TestALE4SequencesAreOneRowEach(t *testing.T) {
	body := renderALE4(t)
	img := func(n int, alt string) string {
		return fmt.Sprintf(`<td><img src="%sp-%02d" alt="%s" width="184" height="400"></td>`, assetBase, n, alt)
	}
	want := "<table>\n" +
		`<tr><th>Cover wall (branch)</th><th width="200">Step 1</th><th width="200">Step 2</th><th>Result</th></tr>` + "\n" +
		`<tr><td>Push and pop, 2 s</td>` + img(9, "Before a 2 s Details push") + img(10, "After the 2 s push and pop") +
		`<td><img src="https://img.shields.io/badge/Works-2ea043" alt="Works"><br><br>The wall resumes in place with no blank edge.</td></tr>` + "\n" +
		`<tr><td>Drift and scroll back</td>` + img(11, "Wall 4 s after load") + img(12, "Hero back after about 15 s scrolled away") +
		`<td><img src="https://img.shields.io/badge/Works-2ea043" alt="Works"><br><br>The wall drifts about one cover per 4 s.</td></tr>` + "\n" +
		"</table>"
	if !strings.Contains(body, want) {
		t.Errorf("screenshots lack\n%s\nin\n%s", want, body)
	}
	screens, _, _ := strings.Cut(body, "## Tests")
	if strings.Contains(screens, "<td></td>") || !strings.Contains(screens, "Show 4 screenshots") {
		t.Errorf("a sequence left empty cells, or the count changed:\n%s", body)
	}
}

// TestALE4PerformanceKeepsEveryMetric shows each metric's latest
// measurement, wherever it was taken: the full profile at 1b15f551 stays
// although later items measured other metrics, the first profile goes
// because the full one measured it again, labels read plainly, and the
// memory regression shows as one.
func TestALE4PerformanceKeepsEveryMetric(t *testing.T) {
	body := renderALE4(t)
	better := badge("Better", colorGreen, "Better")
	same := badge("No change", colorGrey, "No change")
	for _, row := range []string{
		"| Idle CPU source hero | 82.6% | 0.8% | -99% | " + better + " |",
		"| Idle CPU source scrolled | 5.54% | 0.75% | -86% | " + better + " |",
		"| Idle CPU home | 23.2% | 4.14% | -82% | " + better + " |",
		"| Idle CPU library | 4.39% | 0.55% | -87% | " + better + " |",
		"| Memory footprint source hero | 206 MB | 258 MB | +25% | " + badge("Higher", colorRed, "Higher") + " |",
		"| Render path CPU source hero | 141% | 18.1% | -87% | " + better + " |",
		"| Idle CPU library pending shimmers | 11.9% | 7.53% | -37% | " + better + " |",
		"| Idle CPU source home hero | 79.7% | 0.7% | -99% | " + better + " |",
		"| Idle CPU home (rebase) | 4.35% | 4.54% | +4% | " + same + " |",
		"| Idle CPU library (rebase) | 0.5% | 0.4% | -20% | " + same + " |",
	} {
		if !strings.Contains(body, row) {
			t.Errorf("performance lacks %q", row)
		}
	}
	if n := strings.Count(body, "\n| Idle CPU") + strings.Count(body, "\n| Memory") + strings.Count(body, "\n| Render"); n != 10 {
		t.Errorf("performance has %d rows, want 10:\n%s", n, body)
	}
	if strings.Contains(body, "| Idle CPU source home hero scrolled away |") || strings.Contains(body, "23.3%") {
		t.Error("the first profile, which the full one measured again, is shown")
	}
	for _, want := range []string{
		"- Each number comes from 5 runs a side, before and after taken in turn.\n",
		"- Idle CPU source home hero compare `main` [`65f2c6d`](https://github.com/aletheia-ios/aletheia/commit/" + shaBase + ") vs an earlier commit of this branch.\n",
		"- Idle CPU home (rebase) and idle CPU library (rebase) compare an earlier commit vs this branch [`a9036fc`](https://github.com/aletheia-ios/aletheia/pull/2/commits/" + ale4Head + ").\n",
		"- The rest compare `main` [`65f2c6d`](https://github.com/aletheia-ios/aletheia/commit/" + shaBase + ") vs an earlier commit of this branch.\n",
		"- A change under 25% counts as no change (10% for idle CPU source home hero).\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("performance footnote lacks\n%s\nin\n%s", want, body)
		}
	}
}

// TestALE4NoteLinksKnownCommits links a commit SHA in a note when it is
// in the PR or on its base, and leaves one the rebase dropped as written.
func TestALE4NoteLinksKnownCommits(t *testing.T) {
	body := renderALE4(t)
	if want := "Base [`f043eea`](https://github.com/aletheia-ios/aletheia/commit/" + ale4Base + ") (refactor"; !strings.Contains(body, want) {
		t.Errorf("note lacks %q:\n%s", want, body)
	}
	if want := "Skipped: `040b1264` test"; !strings.Contains(body, want) {
		t.Errorf("note lacks %q:\n%s", want, body)
	}
	in := ale4Input(t)
	got := ReferencedSHAs(in.Manifest, in.StageStarts, in.Texts, in.BaseSHA)
	for _, sha := range []string{"f043eea7", "040b1264", ale4Profiled, ale4PreRebase} {
		if !strings.Contains(strings.Join(got, " "), sha) {
			t.Errorf("ReferencedSHAs lacks %s: %v", sha, got)
		}
	}
}
