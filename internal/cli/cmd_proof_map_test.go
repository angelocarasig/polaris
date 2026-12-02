package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// trackMap commits the feature map fixture at rel in the session's
// worktree.
func (s proofSession) trackMap(t *testing.T, rel string) {
	t.Helper()
	// The session has changed directory; find the fixture from this file.
	_, self, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(self), "..", "..", "featuremap", "testdata", "screens.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(s.worktree, rel), string(data))
	gitT(t, s.worktree, "add", rel)
	gitT(t, s.worktree, "commit", "-q", "-m", "test: add "+rel)
}

func (s proofSession) configureMap(t *testing.T, rel string) {
	t.Helper()
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"), "mode = \"supervised\"\n\n[proof]\nfeature_map = \""+rel+"\"\n")
}

func proofConfigFeatureMap(t *testing.T) *string {
	t.Helper()
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got struct {
		FeatureMap *string `json:"feature_map"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	return got.FeatureMap
}

// TestProofConfigFeatureMap reports [proof] feature_map, or else the one
// *screens.json file the worktree tracks; null when there is none or
// several to choose from.
func TestProofConfigFeatureMap(t *testing.T) {
	s := newProofSession(t)
	s.trackMap(t, "Demos/ScreenMap/screens.json")
	if got := proofConfigFeatureMap(t); got == nil || *got != "Demos/ScreenMap/screens.json" {
		t.Fatalf("feature_map = %v, want the one tracked map", got)
	}

	s.trackMap(t, "Other/screens.json")
	if got := proofConfigFeatureMap(t); got != nil {
		t.Fatalf("feature_map = %q with two tracked maps, want null", *got)
	}

	s.configureMap(t, "Other/screens.json")
	if got := proofConfigFeatureMap(t); got == nil || *got != "Other/screens.json" {
		t.Fatalf("feature_map = %v, want the configured map", got)
	}
}

// TestProofMapPath prints the steps from the map's start to a screen,
// each with its gesture, trigger and the screen it reaches.
func TestProofMapPath(t *testing.T) {
	s := newProofSession(t)
	s.trackMap(t, "Demos/ScreenMap/screens.json")

	out, err := runProofCmd(t, "", "map", "path", "reader.page")
	if err != nil {
		t.Fatalf("proof map path: %v", err)
	}
	for _, want := range []string{
		"From app.launch.loading (Launch) to reader.page (Reader), 4 steps:",
		"1. auto: Bootstrap finishes → app.tabs.bar (Tabs)",
		"4. tap: Tap \"Read\" → reader.page (Reader)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	out, err = runProofCmd(t, "", "map", "path", "sources.trust.secure", "--from", "settings.main", "--json")
	if err != nil {
		t.Fatalf("proof map path --json: %v", err)
	}
	var got struct {
		Map   string `json:"map"`
		From  string `json:"from"`
		Steps []struct {
			To, Trigger, Gesture, Title string
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Map != "Demos/ScreenMap/screens.json" || got.From != "settings.main" || len(got.Steps) != 2 ||
		got.Steps[1].To != "sources.trust.secure" || got.Steps[1].Title != "Trust This Source?" {
		t.Fatalf("path = %+v, want 2 steps from settings.main", got)
	}

	if _, err := runProofCmd(t, "", "map", "path", "reader"); err == nil || !strings.Contains(err.Error(), "reader.page") {
		t.Fatalf("unknown screen: %v, want the near matches named", err)
	}
}

func TestProofMapCheck(t *testing.T) {
	s := newProofSession(t)
	if _, err := runProofCmd(t, "", "map", "check"); err == nil || !strings.Contains(err.Error(), "no feature map") {
		t.Fatalf("check without a map: %v, want it said", err)
	}

	s.trackMap(t, "Demos/ScreenMap/screens.json")
	out, err := runProofCmd(t, "", "map", "check")
	if err != nil || !strings.Contains(out, "Demos/ScreenMap/screens.json: 10 screens, 11 edges, start app.launch.loading") {
		t.Fatalf("check = %q, %v; want the map summarised", out, err)
	}

	writeTestFile(t, filepath.Join(s.worktree, "Demos", "ScreenMap", "screens.json"),
		`{"nodes":[{"id":"a"}],"edges":[{"from":"a","to":"b","trigger":"Tap"}]}`)
	if _, err := runProofCmd(t, "", "map", "check"); err == nil || !strings.Contains(err.Error(), `leads to "b", which is not a screen`) {
		t.Fatalf("check of a broken map: %v, want the problem named", err)
	}
}
