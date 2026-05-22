// Package delivery holds pure helpers for delivering an order as a PR.
package delivery

import (
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/tracker"
)

// Workpad is what Polaris shows on an order's tracker issue: one comment,
// replaced as the order progresses.
type Workpad struct {
	OrderID string `json:"order_id"`
	// Round is the review round; 0 is the original pipeline.
	Round      int            `json:"round"`
	Stages     []WorkpadStage `json:"stages"`
	PRURL      string         `json:"pr_url,omitempty"`
	ProofLinks []ProofLink    `json:"proof_links,omitempty"`
}

// WorkpadStage is one stage row.
type WorkpadStage struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	// Note is the stage's latest error, if any.
	Note string `json:"note,omitempty"`
}

// ProofLink is one uploaded piece of proof.
type ProofLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// RenderWorkpad renders w as markdown. The output starts with
// tracker.WorkpadMarker, so the tracker can find the comment again, and is
// the same for the same Workpad.
func RenderWorkpad(w Workpad) string {
	var b strings.Builder
	b.WriteString(tracker.WorkpadMarker)
	b.WriteString("\n## Polaris workpad\n\n")
	fmt.Fprintf(&b, "**Order:** `%s`", inline(w.OrderID))
	if w.Round > 0 {
		fmt.Fprintf(&b, " · **Review round:** %d", w.Round)
	}
	b.WriteString("\n")
	if url := strings.TrimSpace(w.PRURL); url != "" {
		fmt.Fprintf(&b, "**Pull request:** %s\n", url)
	}

	b.WriteString("\n### Stages\n\n")
	if len(w.Stages) == 0 {
		b.WriteString("No stages yet.\n")
	} else {
		b.WriteString("| # | Stage | Kind | Status | Note |\n")
		b.WriteString("|---|---|---|---|---|\n")
		for i, stage := range w.Stages {
			fmt.Fprintf(&b, "| %d | %s | %s | %s | %s |\n",
				i+1, cell(stage.Name), cell(stage.Kind), cell(stage.Status), cell(stage.Note))
		}
	}

	if len(w.ProofLinks) > 0 {
		b.WriteString("\n### Proof\n\n")
		for _, link := range w.ProofLinks {
			title := inline(link.Title)
			if title == "" {
				title = link.URL
			}
			fmt.Fprintf(&b, "- [%s](%s)\n", strings.ReplaceAll(title, "]", "\\]"), strings.TrimSpace(link.URL))
		}
	}
	return b.String()
}

// inline collapses whitespace, so a value stays on one line.
func inline(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// cell makes s safe inside a markdown table cell.
func cell(s string) string {
	return strings.ReplaceAll(inline(s), "|", "\\|")
}
