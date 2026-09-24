package skills_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestReportChecks runs each role's check-report.sh on a complete report
// and on reports missing what the role must hand back.
func TestReportChecks(t *testing.T) {
	gather := "# Gather\n\n## Affected code\nreader/zoom.go:12 Zoom\n\n## Examples to copy\nreader/pan.go\n\n" +
		"## Docs and tests\nNone. Searched docs/.\n\n## History\n#41 added it.\n\n## Outside research\nNone.\n\n" +
		"## Screens\nNone. No screens.json in the repository.\n\n## Open questions\nNone.\n"
	chart := "## State chart\n```mermaid\nstateDiagram-v2\n  [*] --> Reading\n  Reading --> Zoomed: you pinch out\n```\n\n"
	panel := "## Panel\n| Reviewer | Pick | Why | Tweak |\n|---|---|---|---|\n| UX designer | A | clear | none |\n" +
		"| Average user | A | easy | nothing |\n| Power user | B | fast | shortcut |\n\n**Verdict:** two pick A.\n\n"
	codeReview := "## Maintainability\n- **non-blocking** reader/zoom.go:4 Scale and scale differ by case only: rename one.\n\n" +
		"## SOLID\nNone.\n\n## Platform APIs\n- **blocking** Reader/ZoomModel.swift:3 ObservableObject: use @Observable.\n\n" +
		"## Copied anti-patterns\nNone.\n\n## API design\nNone.\n"
	design := func(chart, panel string) string {
		return "## Feasibility\nYes.\n\n## Approach\nUse the store.\n\n## Gotchas\nCleared: none.\n\n" + chart + panel +
			"## Tests and proof\nreader/zoom_test.go\n"
	}
	tests := []struct {
		name, script, report, wantErr string
	}{
		{"complete gather", "gather", gather, ""},
		{"gather without screens", "gather", strings.Replace(gather, "## Screens\n", "## Notes\n", 1), `no "## Screens" section`},
		{"empty gather section", "gather", strings.Replace(gather, "## History\n#41 added it.\n", "## History\n\n", 1), `"## History" is empty`},
		{"complete design review", "review-design", design(chart, panel), ""},
		{"not UI-facing", "review-design", design(chart, "## Panel\nNot UI-facing: a CLI flag.\n\n"), ""},
		{"no mermaid chart", "review-design", design("## State chart\nReading, then zoomed.\n\n", panel), "no ```mermaid block starting stateDiagram-v2"},
		{"flowchart instead", "review-design", design(strings.Replace(chart, "stateDiagram-v2", "flowchart TD", 1), panel), "stateDiagram-v2"},
		{"panel missing a persona", "review-design", design(chart, strings.Replace(panel, "| Power user | B | fast | shortcut |\n", "", 1)), "Power user rows"},
		{"no gotchas", "review-design", strings.Replace(design(chart, panel), "## Gotchas\nCleared: none.\n\n", "", 1), `no "## Gotchas" section`},
		{"CRLF and trailing spaces", "gather", strings.ReplaceAll(strings.ReplaceAll(gather, "\n## ", "  \r\n## "), "\n", "\r\n"), ""},
		{"gather out of order", "gather", strings.Replace(strings.Replace(gather, "## History\n#41 added it.\n\n", "", 1),
			"## Affected code\n", "## History\n#41 added it.\n\n## Affected code\n", 1), "out of order"},
		{"design review out of order", "review-design", "## Approach\nUse the store.\n\n## Feasibility\nYes.\n\n## Gotchas\nCleared: none.\n\n" + chart + panel +
			"## Tests and proof\nreader/zoom_test.go\n", "out of order"},
		{"one persona three times", "review-design", design(chart, strings.NewReplacer("| Average user |", "| UX designer |", "| Power user |", "| UX designer |").Replace(panel)),
			"Power user rows"},
		{"chart not first in its block", "review-design", design(strings.Replace(chart, "```mermaid\n", "```mermaid\n%% zoom\n", 1), panel), "first line"},
		{"complete code review", "review-code", codeReview, ""},
		{"unmarked finding", "review-code", strings.Replace(codeReview, "- **non-blocking** reader/zoom.go:4", "- reader/zoom.go:4", 1), "not marked **blocking** or **non-blocking**"},
		{"other list marker", "review-code", strings.Replace(codeReview, "- **blocking** Reader", "* **blocking** Reader", 1), "not a finding"},
		{"numbered finding", "review-code", strings.Replace(codeReview, "- **blocking** Reader", "1. **blocking** Reader", 1), "not a finding"},
		{"prose in a section", "review-code", strings.Replace(codeReview, "## SOLID\nNone.\n", "## SOLID\nLooks fine to me.\n", 1), "not a finding"},
		{"indented continuation", "review-code", strings.Replace(codeReview, "rename one.\n", "rename one.\n  It reads as a typo.\n", 1), ""},
		{"code review without SOLID", "review-code", strings.Replace(codeReview, "## SOLID\nNone.\n\n", "", 1), `no "## SOLID" section`},
		{"code review out of order", "review-code", strings.Replace(strings.Replace(codeReview, "## SOLID\nNone.\n\n", "", 1),
			"## Maintainability\n", "## SOLID\nNone.\n\n## Maintainability\n", 1), "out of order"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := filepath.Join(t.TempDir(), "report.md")
			if err := os.WriteFile(report, []byte(tt.report), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", filepath.Join(tt.script, "scripts", "check-report.sh"), report)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("check-report.sh: %v\n%s", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("check-report.sh = %v, %q; want a failure saying %q", err, stderr.String(), tt.wantErr)
			}
		})
	}
}
