package proof

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestInvalidatesByKind is the one rule for whether a changed path makes
// proof stale.
//   - Markdown and .polaris/brain never do.
//   - For screenshots, videos and perf, test files, lint and format config,
//     flows, project skills, todos.md and a config.toml whose proof
//     sections did not change don't either: they cannot change what the
//     app shows or how fast it is.
//   - For test results and the other kinds, the pilot's own commits don't:
//     .polaris/proof/ and the feature map.
//   - Everything else does, for every kind.
func TestInvalidatesByKind(t *testing.T) {
	visual := []Kind{KindScreenshot, KindVideo, KindPerf}
	strict := []Kind{KindTests, KindDocs, KindQuality}
	facts := Facts{FeatureMap: "Demos/ScreenMap/screens.json", Packages: map[string]bool{"web": true, "packages/ui": true}}
	for _, tt := range []struct {
		path   string
		visual bool // stales screenshot, video and perf proof
		strict bool // stales tests, docs and quality proof
	}{
		{"app/zoom.go", true, true},
		{"Reader/Zoom.swift", true, true},
		{"web/src/zoom.tsx", true, true},
		{"app/testing.go", true, true},
		{"contests/score.go", true, true},
		{"app/zoom_test.go", false, true},
		// Swift: *Tests.swift inside a folder named *Tests, as Xcode names
		// test targets; the same name in the app is app code.
		{"AletheiaTests/ReaderTests.swift", false, true},
		{"AppTests/Reader/ZoomTests.swift", false, true},
		{"Tests/ReaderTests/ZoomTests.swift", false, true},
		{"Reader/ZoomTests.swift", true, true},
		{"Aletheia/Tests.swift", true, true},
		// tests/ at the top level or in a package; __tests__/ anywhere; a
		// tests folder elsewhere, such as an app/ route, is app code.
		{"tests/e2e/zoom.ts", false, true},
		{"web/tests/zoom.ts", false, true},
		{"packages/ui/tests/button.ts", false, true},
		{"web/src/__tests__/zoom.ts", false, true},
		{"web/app/tests/page.tsx", true, true},
		{"app/tests/page.tsx", true, true},
		{"src/tests/fixtures.ts", true, true},
		{"web/src/zoom.test.ts", false, true},
		{"web/src/zoom.test.tsx", false, true},
		{"web/src/zoom.spec.ts", false, true},
		{"web/src/zoom.spec.tsx", false, true},
		{".swift-format", false, true},
		{".swiftlint.yml", false, true},
		{"web/.eslintrc.json", false, true},
		{"web/.eslintrc.cjs", false, true},
		{"ui/.oxlintrc.json", false, true},
		{".golangci.yml", false, true},
		// .polaris/: flows, skills, todos and unchanged proof config leave
		// screenshots current; the pilot's flows and map leave tests current.
		{".polaris/config.toml", false, true},
		{".polaris/proof/flows/zoom.txt", false, false},
		{".polaris/proof/baseline.json", true, false},
		{"Demos/ScreenMap/screens.json", true, false},
		{".polaris/skills/pilot/scripts/run.sh", false, true},
		{".polaris/todos.md", false, false},
		{".polaris/hooks.toml", true, true},
		{"README.md", false, false},
		{"docs/guide.MD", false, false},
		{".polaris/brain/codebase/note.txt", false, false},
	} {
		for _, kind := range visual {
			if got := Invalidates(kind, tt.path, facts); got != tt.visual {
				t.Errorf("Invalidates(%s, %s) = %v, want %v", kind, tt.path, got, tt.visual)
			}
		}
		for _, kind := range strict {
			if got := Invalidates(kind, tt.path, facts); got != tt.strict {
				t.Errorf("Invalidates(%s, %s) = %v, want %v", kind, tt.path, got, tt.strict)
			}
		}
	}

	// A proof section that changed makes config.toml count for screenshots.
	changed := facts
	changed.ProofConfigChanged = true
	if !Invalidates(KindScreenshot, ".polaris/config.toml", changed) {
		t.Error("a changed [proof] section left a screenshot current")
	}
	// With no feature map, a screens.json is a file like any other.
	if !Invalidates(KindTests, "Demos/ScreenMap/screens.json", Facts{}) {
		t.Error("screens.json counted as the feature map when the project has none")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitIn(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "change")
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// TestStaleReadsTheDiffByKind applies the rule to the paths git says
// changed between the proof's commit and the head: a commit of tests,
// lint config and .polaris/ leaves a screenshot and perf current and
// makes the test results stale; a code commit makes all of them stale.
func TestStaleReadsTheDiffByKind(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	proved := commitIn(t, dir, map[string]string{"app/zoom.go": "package app\n"})
	checks := commitIn(t, dir, map[string]string{
		"app/zoom_test.go":     "package app\n",
		".swiftlint.yml":       "opt_in_rules: [empty_count]\n",
		".polaris/config.toml": "mode = \"auto\"\n",
	})
	code := commitIn(t, dir, map[string]string{"app/zoom.go": "package app\n\nfunc Zoom() {}\n"})

	for _, tt := range []struct {
		kind Kind
		to   string
		want bool
	}{
		{KindScreenshot, checks, false},
		{KindPerf, checks, false},
		{KindVideo, checks, false},
		{KindTests, checks, true},
		{KindScreenshot, code, true},
		{KindTests, code, true},
	} {
		got, err := Stale(dir, tt.kind, proved, tt.to)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("Stale(%s, to %s) = %v, want %v", tt.kind, tt.to[:7], got, tt.want)
		}
	}
}

// TestStaleFindsPackageTestFolders counts a tests/ folder as tests when
// its parent holds a package manifest at the head, and as app code when
// not, as in an app/ route.
func TestStaleFindsPackageTestFolders(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	proved := commitIn(t, dir, map[string]string{"web/package.json": "{}\n", "web/app/page.tsx": "export {}\n"})
	packageTests := commitIn(t, dir, map[string]string{"web/tests/zoom.ts": "export {}\n"})
	route := commitIn(t, dir, map[string]string{"web/app/tests/page.tsx": "export {}\n"})
	sub := filepath.Join(dir, "web", "app")
	for _, from := range []string{dir, sub} {
		if got, err := Stale(from, KindScreenshot, proved, packageTests); err != nil || got {
			t.Errorf("from %s: screenshot after web/tests = %v, %v; want current", from, got, err)
		}
	}
	if got, err := Stale(dir, KindScreenshot, packageTests, route); err != nil || !got {
		t.Errorf("screenshot after web/app/tests = %v, %v; want stale, a route", got, err)
	}
}

const proofConfig = `mode = "auto"

[proof.ios]
project = "App.xcodeproj"
scheme = "App"
simulators = 2
`

// TestStaleReadsTheProofConfig parses config.toml at both commits: a
// change outside [proof] and [proof.ios], such as a ratchet, leaves a
// screenshot current; a new scheme builds another app, so it makes the
// screenshot stale.
func TestStaleReadsTheProofConfig(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	proved := commitIn(t, dir, map[string]string{"app/zoom.go": "package app\n", ".polaris/config.toml": proofConfig})
	ratchet := commitIn(t, dir, map[string]string{".polaris/config.toml": proofConfig +
		"\n[[enforce.ratchet]]\nname = \"unclamped scale\"\npattern = 'return scale'\n"})
	scheme := commitIn(t, dir, map[string]string{".polaris/config.toml": strings.Replace(proofConfig, `scheme = "App"`, `scheme = "AppDev"`, 1)})
	broken := commitIn(t, dir, map[string]string{".polaris/config.toml": "[proof.ios\n"})

	for _, tt := range []struct {
		name string
		to   string
		want bool
	}{
		{"a ratchet added", ratchet, false},
		{"the scheme changed", scheme, true},
		{"config.toml no longer parses", broken, true},
	} {
		got, err := Stale(dir, KindScreenshot, proved, tt.to)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("%s: screenshot stale = %v, want %v", tt.name, got, tt.want)
		}
	}
	if got, err := Stale(dir, KindTests, proved, ratchet); err != nil || !got {
		t.Errorf("a ratchet added: tests stale = %v, %v; want stale, the checks changed", got, err)
	}
}

// TestStaleKeepsTestsAcrossThePilotsCommits leaves test results current
// across what the pilot commits: flows under .polaris/proof/ and the
// feature map, the one tracked *screens.json or the file [proof]
// feature_map names at the head.
func TestStaleKeepsTestsAcrossThePilotsCommits(t *testing.T) {
	t.Run("a tracked screens.json", func(t *testing.T) {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q")
		proved := commitIn(t, dir, map[string]string{"app/zoom.go": "package app\n", "Demos/ScreenMap/screens.json": "{}\n"})
		piloted := commitIn(t, dir, map[string]string{
			".polaris/proof/flows/zoom.txt": "tap --id zoom\n# screenshot: zoomed\n",
			"Demos/ScreenMap/screens.json":  `{"start":"reader"}` + "\n",
		})
		// Callers run git in .polaris/state, below the root: the map is
		// found from there too.
		state := filepath.Join(dir, ".polaris", "state")
		if err := os.MkdirAll(state, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, from := range []string{dir, state} {
			if got, err := Stale(from, KindTests, proved, piloted); err != nil || got {
				t.Errorf("from %s: tests stale = %v, %v; want current across the pilot's flow and map", from, got, err)
			}
		}
		code := commitIn(t, dir, map[string]string{"app/zoom.go": "package app\n\nfunc Zoom() {}\n"})
		if got, err := Stale(dir, KindTests, proved, code); err != nil || !got {
			t.Errorf("tests stale after code = %v, %v; want stale", got, err)
		}
	})
	t.Run("[proof] feature_map", func(t *testing.T) {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q")
		proved := commitIn(t, dir, map[string]string{
			"app/zoom.go":           "package app\n",
			"maps/app.json":         "{}\n",
			"maps/old-screens.json": "{}\n",
			"other/screens.json":    "{}\n",
			".polaris/config.toml":  proofConfig + "\n[proof]\nfeature_map = \"maps/app.json\"\n",
		})
		mapped := commitIn(t, dir, map[string]string{"maps/app.json": `{"start":"reader"}` + "\n"})
		if got, err := Stale(dir, KindTests, proved, mapped); err != nil || got {
			t.Errorf("tests stale = %v, %v; want current across the configured map", got, err)
		}
		other := commitIn(t, dir, map[string]string{"other/screens.json": `{"start":"x"}` + "\n"})
		if got, err := Stale(dir, KindTests, mapped, other); err != nil || !got {
			t.Errorf("tests stale = %v, %v; want stale: another screens.json is not the configured map", got, err)
		}
	})
}
