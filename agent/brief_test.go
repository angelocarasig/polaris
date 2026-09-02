package agent

import (
	"path/filepath"
	"testing"
)

func TestRenderBrief(t *testing.T) {
	got := RenderBrief(Brief{
		OrderID: "ALE-12", AgentID: "student-1", Role: "student",
		Goal:        "Pinch zoom works on every reader page.",
		Criteria:    []string{"zoom works on single and spread pages", "the reader tests pass"},
		Inputs:      []string{".polaris/state/orders/ALE-12/agents/gatherer-1/report.md"},
		Constraints: []string{"no new dependencies"},
		Scope:       []string{"Reader/", "ReaderTests/"},
		Notes:       "The spread layout is in ReaderSpreadView.\n",
	})
	want := `# Brief: student-1 (student), order ALE-12

## Goal

Pinch zoom works on every reader page.

## Success criteria

- zoom works on single and spread pages
- the reader tests pass

## Inputs

- .polaris/state/orders/ALE-12/agents/gatherer-1/report.md

## Constraints

- no new dependencies

## Scope

- Reader/
- ReaderTests/

## Report

A markdown summary: what you did, what you found, what is left, and the files you changed, with each success criterion marked met or not met and why.

You are done only when you have registered it with ` + "`polaris agent report --summary <file>`" + ` (add ` + "`--blocked`" + ` if you cannot go on without the driver). Ending without a report counts as not done.

## Notes

The spread layout is in ReaderSpreadView.
`
	if got != want {
		t.Fatalf("brief:\n%s\nwant:\n%s", got, want)
	}
}

// TestRenderBriefMinimal writes "None." for empty lists and leaves out the
// notes; a report format given replaces the default.
func TestRenderBriefMinimal(t *testing.T) {
	got := RenderBrief(Brief{OrderID: "42", AgentID: "r-1", Role: "reviewer", Goal: "Review the diff.", ReportFormat: "A list of findings."})
	want := `# Brief: r-1 (reviewer), order 42

## Goal

Review the diff.

## Success criteria

None.

## Inputs

None.

## Constraints

None.

## Scope

None.

## Report

A list of findings.

You are done only when you have registered it with ` + "`polaris agent report --summary <file>`" + ` (add ` + "`--blocked`" + ` if you cannot go on without the driver). Ending without a report counts as not done.
`
	if got != want {
		t.Fatalf("brief:\n%s\nwant:\n%s", got, want)
	}
}

func TestHandoverPaths(t *testing.T) {
	root := filepath.Join("state")
	for got, want := range map[string]string{
		PlanPath(root, "42"):                filepath.Join(root, "orders", "42", "plan.md"),
		LogPath(root, "42"):                 filepath.Join(root, "orders", "42", "log.md"),
		BriefPath(root, "42", "student-1"):  filepath.Join(root, "orders", "42", "agents", "student-1", "brief.md"),
		ReportPath(root, "42", "student-1"): filepath.Join(root, "orders", "42", "agents", "student-1", "report.md"),
	} {
		if got != want {
			t.Errorf("path = %s, want %s", got, want)
		}
	}
}
