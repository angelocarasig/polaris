package delivery

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/tracker"
)

var updateGolden = flag.Bool("update", false, "rewrite the workpad golden files")

func TestRenderWorkpadGolden(t *testing.T) {
	tests := []struct {
		name string
		pad  Workpad
	}{
		{name: "empty", pad: Workpad{OrderID: "ENG-12"}},
		{
			name: "in_progress",
			pad: Workpad{
				OrderID: "ENG-12",
				Stages: []WorkpadStage{
					{Name: "implement", Kind: "work", Status: "completed"},
					{Name: "test-proof", Kind: "proof", Status: "running"},
				},
			},
		},
		{
			name: "review_round",
			pad: Workpad{
				OrderID: "ENG-12",
				Round:   2,
				PRURL:   "https://github.com/o/r/pull/7",
				Stages: []WorkpadStage{
					{Name: "implement", Kind: "work", Status: "completed"},
					{Name: "land", Kind: "land", Status: "failed", Note: "checks failed |\nlint"},
					{Name: "revise", Kind: "revise", Status: "pending"},
				},
				ProofLinks: []ProofLink{
					{Title: "Demo [video]", URL: "https://github.com/user-attachments/assets/1"},
					{URL: "https://github.com/user-attachments/assets/2"},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderWorkpad(tt.pad)
			if !strings.HasPrefix(got, tracker.WorkpadMarker+"\n") {
				t.Fatalf("workpad does not start with the marker:\n%s", got)
			}
			if again := RenderWorkpad(tt.pad); again != got {
				t.Fatal("rendering the same workpad twice differs")
			}
			path := filepath.Join("testdata", "workpad_"+tt.name+".md")
			if *updateGolden {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create): %v", err)
			}
			if got != string(want) {
				t.Fatalf("workpad mismatch for %s\n--- got\n%s\n--- want\n%s", path, got, want)
			}
		})
	}
}
