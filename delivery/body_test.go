package delivery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

func iosManifest(t *testing.T) proof.Manifest {
	return proof.Manifest{OrderID: "ENG-12", Items: []proof.ProofItem{
		{ID: "v1", Kind: proof.KindVideo, Title: "Old demo", File: "v1.mp4", SHA: "1111111aaaa", Stage: "verify-ios", CreatedAt: bodyT0},
		{ID: "v2", Kind: proof.KindVideo, Title: "Login demo", Caption: "Signs in with a bad password, then a good one", File: "v2.mp4", SHA: "2222222bbbb", Stage: "verify-ios", CreatedAt: bodyT0.Add(time.Hour)},
		{ID: "s1", Kind: proof.KindScreenshot, Title: "Old error", File: "s1.png", SHA: "1111111aaaa", Stage: "verify-ios", CreatedAt: bodyT0},
		{ID: "s2", Kind: proof.KindScreenshot, Title: "Error state", Caption: "Wrong password", File: "s2.png", SHA: "2222222bbbb", Stage: "verify-ios", CreatedAt: bodyT0.Add(time.Hour)},
		{ID: "s3", Kind: proof.KindScreenshot, Title: "Signed in [home]", File: "s3.png", SHA: "2222222bbbb", Stage: "verify-ios", CreatedAt: bodyT0.Add(time.Hour), Meta: map[string]any{"dirty": true}},
		{ID: "t1", Kind: proof.KindTests, Title: "Unit tests", File: "t1.json", SHA: "2222222bbbb", Stage: "test-proof", CreatedAt: bodyT0.Add(time.Hour),
			Meta: meta(t, `{"runner":"xcresult","passed":41,"failed":0,"skipped":1,"duration_s":12.34,"coverage_pct":81.25,"coverage_delta_pct":0.5}`)},
		{ID: "d1", Kind: proof.KindDocs, Title: "Docs", File: "d1.md", SHA: "2222222bbbb", Stage: "docs", CreatedAt: bodyT0.Add(time.Hour),
			Meta: meta(t, `{"files":[{"path":"docs/login.md","summary":"Documents the error states"},{"path":"README.md"}]}`)},
		{ID: "q1", Kind: proof.KindQuality, Title: "Quality review", File: "q1.md", SHA: "2222222bbbb", Stage: "quality", CreatedAt: bodyT0.Add(time.Hour)},
	}}
}

func TestRenderPRBodyGolden(t *testing.T) {
	tests := []struct {
		name string
		in   func(t *testing.T) PRBodyInput
		want []string // attachments
	}{
		{
			name: "ios",
			in: func(t *testing.T) PRBodyInput {
				return PRBodyInput{
					OrderID:   "ENG-12",
					IssueKey:  "ENG-12",
					Title:     "Show login errors",
					Rationale: "The login screen swallowed errors. It now shows why sign-in failed.",
					Plan:      []string{"ignored when there is a rationale"},
					Manifest:  iosManifest(t),
					Texts:     map[string]string{"q1": "No blocking issues.\n\n- Naming is consistent.\n"},
				}
			},
			want: []string{"v2.mp4", "s2.png", "s3.png"},
		},
		{
			name: "tests_only",
			in: func(t *testing.T) PRBodyInput {
				return PRBodyInput{
					OrderID: "polaris-7",
					Title:   "Fix the parser",
					Plan:    []string{"Find the bug", "  Fix   it ", ""},
					Manifest: proof.Manifest{Items: []proof.ProofItem{
						{ID: "t1", Kind: proof.KindTests, Title: "Go tests", File: "t1.json", SHA: "abcdef0123", Stage: "test-proof", CreatedAt: bodyT0,
							Meta: meta(t, `{"runner":"gotest","passed":10,"failed":0,"skipped":0,"duration_s":3,"coverage_pct":null}`)},
						{ID: "t2", Kind: proof.KindTests, Title: "Integration | e2e", File: "t2.json", SHA: "abcdef0123", Stage: "e2e-proof", CreatedAt: bodyT0,
							Meta: meta(t, `{"passed":3,"failed":2,"skipped":0,"duration_s":40.5,"failures":[{"name":"TestLogin","message":"want 200,\ngot 500","file":"e2e/login_test.go","line":42},{"name":"TestLogout","message":"timeout"}]}`)},
					}},
				}
			},
			want: []string{},
		},
		{
			// Perf items with a regression come first; each metric shows
			// its runs, medians with ranges, change, threshold and verdict.
			name: "perf",
			in: func(t *testing.T) PRBodyInput {
				return PRBodyInput{
					OrderID: "polaris-9",
					Title:   "Speed up launch",
					Plan:    []string{"Decode assets lazily"},
					Manifest: proof.Manifest{Items: []proof.ProofItem{
						{ID: "t1", Kind: proof.KindTests, Title: "Go tests", File: "t1.json", SHA: "abcdef0123", Stage: "test-proof", CreatedAt: bodyT0,
							Meta: meta(t, `{"runner":"gotest","passed":10,"failed":0,"skipped":0,"duration_s":3,"coverage_pct":null}`)},
						{ID: "p1", Kind: proof.KindPerf, Title: "Launch", Caption: "Cold launch on iPhone 17", File: "p1.md", SHA: "abcdef0123", CreatedAt: bodyT0,
							Meta: meta(t, `{"base_sha":"9f8e7d6c5b","regressions":0,"metrics":[{"name":"cold launch","unit":"ms","better":"lower","runs":7,"threshold_pct":5,`+
								`"base":2304,"head":1395,"base_iqr":[2295,2320],"head_iqr":[1390,1405],"base_range":[2280,2350],"head_range":[1380,1420],"change_pct":-39.45,"verdict":"improved"}]}`)},
						{ID: "p2", Kind: proof.KindPerf, Title: "Scroll | library", File: "p2.md", SHA: "abcdef0123", CreatedAt: bodyT0,
							Meta: meta(t, `{"base_sha":"9f8e7d6c5b","regressions":2,"metrics":[`+
								`{"name":"scroll frame","unit":"ms","better":"lower","runs":7,"threshold_pct":5,"base":8,"head":9.6,"base_iqr":[7.9,8.1],"head_iqr":[9.5,9.7],"base_range":[7.8,8.2],"head_range":[9.4,9.9],"change_pct":20,"verdict":"regressed"},`+
								`{"name":"search","unit":"ms","better":"lower","runs":5,"threshold_pct":5,"base":100,"head":103,"base_iqr":[99.5,100.5],"head_iqr":[102.5,103.5],"base_range":[99,101],"head_range":[102,104],"change_pct":3,"verdict":"worse, within threshold"},`+
								`{"name":"errors","unit":"count","better":"lower","runs":5,"threshold_pct":0,"base":0,"head":2,"base_iqr":[0,0],"head_iqr":[1.5,2.5],"base_range":[0,0],"head_range":[1,3],"change_pct":null,"verdict":"regressed"}]}`)},
					}},
				}
			},
			want: []string{},
		},
		{
			name: "empty",
			in: func(t *testing.T) PRBodyInput {
				return PRBodyInput{OrderID: "polaris-8", IssueKey: "ENG-8", Title: "Tidy logging"}
			},
			want: []string{},
		},
		{
			name: "round_2",
			in: func(t *testing.T) PRBodyInput {
				m := iosManifest(t)
				// A same-SHA retry of verify-ios in round 2 re-registered
				// only a screenshot: the round-1 screenshots of that SHA are
				// superseded, the video is kept.
				m.Items = append(m.Items, proof.ProofItem{
					ID: "s4", Kind: proof.KindScreenshot, Title: "Error state, round 2", File: "s4.png",
					SHA: "2222222bbbb", Stage: "verify-ios", CreatedAt: bodyT0.Add(3 * time.Hour),
				})
				return PRBodyInput{
					OrderID:     "ENG-12",
					IssueKey:    "ENG-12",
					Title:       "Show login errors",
					Rationale:   "The login screen swallowed errors.",
					Round:       2,
					Manifest:    m,
					StageStarts: proof.StageStarts{"verify-ios": bodyT0.Add(2 * time.Hour)},
				}
			},
			want: []string{"v2.mp4", "s4.png"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := RenderPRBody(tt.in(t))
			if err != nil {
				t.Fatalf("RenderPRBody: %v", err)
			}
			if !reflect.DeepEqual(body.Attachments, tt.want) {
				t.Errorf("attachments = %q, want %q", body.Attachments, tt.want)
			}
			golden := filepath.Join("testdata", "pr_body_"+tt.name+".md")
			if *updateGolden {
				if err := os.WriteFile(golden, []byte(body.Markdown), 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read golden (run with -update to create): %v", err)
			}
			if body.Markdown != string(want) {
				t.Errorf("body mismatch\n--- got ---\n%s\n--- want ---\n%s", body.Markdown, want)
			}
		})
	}
}

func TestRenderPRBodyShowsOnlyNewestVideoAloneInParagraph(t *testing.T) {
	body, err := RenderPRBody(PRBodyInput{OrderID: "ENG-12", Manifest: iosManifest(t)})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if strings.Contains(body.Markdown, "v1.mp4") {
		t.Error("superseded video is in the body")
	}
	if !strings.Contains(body.Markdown, "\n\n![demo](v2.mp4)\n\n") {
		t.Errorf("newest video is not alone in its paragraph:\n%s", body.Markdown)
	}
}

func TestRenderPRBodyCustomTemplate(t *testing.T) {
	in := PRBodyInput{OrderID: "ENG-12", IssueKey: "ENG-12", Rationale: "Why.", Manifest: iosManifest(t),
		Template: "# Review me\n\n{{.Summary}}{{.Screenshots}}"}
	body, err := RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if !strings.HasPrefix(body.Markdown, "# Review me\n\n## Summary\n\nWhy.") {
		t.Errorf("template layout not used:\n%s", body.Markdown)
	}
	if strings.Contains(body.Markdown, "## Demo") {
		t.Error("template left out Demo, but the body has it")
	}
	if !strings.HasSuffix(body.Markdown, "Fixes ENG-12 · Review round 0\n\n"+PRBodyMarker+"\n") {
		t.Errorf("footer not appended:\n%s", body.Markdown)
	}
	if want := []string{"s2.png", "s3.png"}; !reflect.DeepEqual(body.Attachments, want) {
		t.Errorf("attachments = %q, want only the referenced %q", body.Attachments, want)
	}

	in.Template = "{{.Summary}}{{.Footer}}"
	body, err = RenderPRBody(in)
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if strings.Count(body.Markdown, PRBodyMarker) != 1 {
		t.Errorf("footer duplicated:\n%s", body.Markdown)
	}
}

func TestRenderPRBodyAttachmentsFollowTemplateOrder(t *testing.T) {
	body, err := RenderPRBody(PRBodyInput{OrderID: "ENG-12", Manifest: iosManifest(t),
		Template: "{{.Screenshots}}{{.Demo}}"})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if want := []string{"s2.png", "s3.png", "v2.mp4"}; !reflect.DeepEqual(body.Attachments, want) {
		t.Fatalf("attachments = %q, want body order %q", body.Attachments, want)
	}
}

// TestRenderedBodiesHaveNoAIMentions checks that nothing Polaris writes into a
// PR body or workpad mentions AI: the rendered bodies, the golden files every
// scenario is checked against, and the workpads. The polaris markers don't
// match the list.
func TestRenderedBodiesHaveNoAIMentions(t *testing.T) {
	body, err := RenderPRBody(PRBodyInput{
		OrderID: "ENG-12", IssueKey: "ENG-12", Title: "Show login errors", Rationale: "Shows why sign-in failed.",
		Round: 1, Manifest: iosManifest(t), Texts: map[string]string{"q1": "No blocking issues.", "d1": "Docs updated."},
	})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	texts := map[string]string{"rendered": body.Markdown}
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
	if !strings.Contains(texts["rendered"], PRBodyMarker) {
		t.Fatal("rendered body lost its marker")
	}
	for name, text := range texts {
		if found := commitmsg.Mentions(text); len(found) > 0 {
			t.Errorf("%s mentions %q", name, found)
		}
	}
}

func TestRenderPRBodyBadTemplate(t *testing.T) {
	for _, tmpl := range []string{"{{.Summary", "{{.Nope}}"} {
		if _, err := RenderPRBody(PRBodyInput{OrderID: "o", Template: tmpl}); err == nil {
			t.Errorf("template %q: want error", tmpl)
		}
	}
}

func TestRenderPRBodySkipsUnsafeFileNames(t *testing.T) {
	body, err := RenderPRBody(PRBodyInput{OrderID: "o", Manifest: proof.Manifest{Items: []proof.ProofItem{
		{ID: "s1", Kind: proof.KindScreenshot, Title: "Evil", File: "x.png) ![y](../../secret", SHA: "abc1234", CreatedAt: bodyT0},
		{ID: "v1", Kind: proof.KindVideo, Title: "Hash", File: "demo#alt.mp4", SHA: "abc1234", CreatedAt: bodyT0},
	}}})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if len(body.Attachments) != 0 || strings.Contains(body.Markdown, "secret") || strings.Contains(body.Markdown, "demo#alt") {
		t.Errorf("unsafe file names reached the body: %q\n%s", body.Attachments, body.Markdown)
	}
}
