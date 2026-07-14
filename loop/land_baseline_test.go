package loop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
)

const (
	provedHead = "1111111111111111111111111111111111111111"
	mergedHead = "2222222222222222222222222222222222222222"
	mergeSHA   = "3333333333333333333333333333333333333333"
	testsJSON  = `{"passed":3,"failed":0,"skipped":0,"coverage":71.5}`
)

// writeLandFiles writes the files checks.sh leaves in state/land/<order>.
func writeLandFiles(t *testing.T, layout paths.Layout, order, testedSHA string) {
	t.Helper()
	dir, err := layout.LandState(order)
	if err != nil {
		t.Fatalf("land dir: %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir land: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, landTestsFile), []byte(testsJSON), 0o644); err != nil {
		t.Fatalf("write tests.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, landTestsSHAFile), []byte(testedSHA+"\n"), 0o644); err != nil {
		t.Fatalf("write tests.sha: %v", err)
	}
}

func TestWriteLandBaseline(t *testing.T) {
	tests := []struct {
		name      string
		tested    string // "" writes no land files
		mergeSHA  string
		order     string
		existing  string
		wantWrote bool
		wantErr   bool
	}{
		{name: "run on the proved head", tested: provedHead, mergeSHA: mergeSHA, order: "o1", wantWrote: true},
		{name: "run on the merged head", tested: mergedHead, mergeSHA: mergeSHA, order: "o1", wantWrote: true},
		{name: "run on another head", tested: "4444444444444444444444444444444444444444", mergeSHA: mergeSHA, order: "o1"},
		{name: "tested head not hex", tested: "HEAD", mergeSHA: mergeSHA, order: "o1"},
		{name: "merge sha not hex", tested: provedHead, mergeSHA: "../../escape", order: "o1"},
		{name: "no merge sha", tested: provedHead, order: "o1"},
		{name: "no land files", mergeSHA: mergeSHA, order: "o1"},
		{name: "baseline exists", tested: provedHead, mergeSHA: mergeSHA, order: "o1", existing: `{"kept":true}`},
		{name: "order id escapes", mergeSHA: mergeSHA, order: "..", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := paths.New(t.TempDir())
			if tt.tested != "" {
				writeLandFiles(t, layout, tt.order, tt.tested)
			}
			target := filepath.Join(layout.ProofBaseline, mergeSHA+".json")
			if tt.existing != "" {
				if err := os.MkdirAll(layout.ProofBaseline, 0o755); err != nil {
					t.Fatalf("mkdir baseline: %v", err)
				}
				if err := os.WriteFile(target, []byte(tt.existing), 0o644); err != nil {
					t.Fatalf("write existing baseline: %v", err)
				}
			}

			wrote, err := writeLandBaseline(layout, tt.order, tt.mergeSHA, mergedHead, provedHead)
			if (err != nil) != tt.wantErr || wrote != tt.wantWrote {
				t.Fatalf("writeLandBaseline = %v, %v; want wrote %v, error %v", wrote, err, tt.wantWrote, tt.wantErr)
			}
			data, readErr := os.ReadFile(target)
			switch {
			case tt.wantWrote:
				if string(data) != testsJSON {
					t.Fatalf("baseline = %q (err %v), want the land test run", data, readErr)
				}
			case tt.existing != "":
				if string(data) != tt.existing {
					t.Fatalf("existing baseline replaced with %q", data)
				}
			default:
				if !errors.Is(readErr, os.ErrNotExist) {
					t.Fatalf("baseline written: %q (err %v)", data, readErr)
				}
			}
			// Nothing but the baseline lands in the baseline directory.
			if entries, _ := os.ReadDir(layout.ProofBaseline); len(entries) > 1 {
				t.Fatalf("baseline dir holds %d entries, want at most 1", len(entries))
			}
		})
	}
}

// TestExternalSyncPRMergedWritesLandBaseline checks that the loop writes the
// coverage baseline merge.sh would have written when it stops the land
// session on pr_merged, before merge.sh got the merge commit.
func TestExternalSyncPRMergedWritesLandBaseline(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("M", state.OrderLanding, 13)
	m := h.order("M")
	m.Delivery.HeadSHA = provedHead
	h.l.canonical.Orders["M"] = m
	layout := paths.New(h.l.projectDir)
	writeLandFiles(t, layout, "M", provedHead)

	h.gh.UpdatePR(13, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = mergeSHA
	})
	if !h.sync() {
		t.Fatal("merge applied nothing")
	}
	h.requireStatus("M", state.OrderCompleted)
	data, err := os.ReadFile(filepath.Join(layout.ProofBaseline, mergeSHA+".json"))
	if err != nil || !strings.Contains(string(data), `"coverage":71.5`) {
		t.Fatalf("baseline = %q (err %v), want the land test run", data, err)
	}
}
