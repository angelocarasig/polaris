package delivery

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/proof"
)

// testGroupTitles are the tests table's section rows.
var testGroupTitles = map[string]string{
	proof.TestGroupUnit: "Unit tests",
	proof.TestGroupUI:   "UI tests",
	proof.TestGroupApp:  "Checks in the app",
}

// maxFailingNames is how many failing tests a row's notes name.
const maxFailingNames = 3

// testsSection is one table of every current tests item: Test | Passed |
// Failed | Skipped | Notes | Commit, sectioned by group. Counts are
// badges, and a single check shows a Pass or Fail badge.
func testsSection(in PRBodyInput, current []proof.ProofItem) string {
	items := ofKind(current, proof.KindTests)
	if len(items) == 0 {
		return ""
	}
	// A row is a test's latest run: a later item of the same group and name
	// takes its predecessor's place.
	byGroup := map[string][]proof.ProofItem{}
	for _, item := range items {
		group := testGroup(item.Meta)
		name := testName(item, proof.ReadTestsRow(item.Meta))
		rows := slices.DeleteFunc(byGroup[group], func(prev proof.ProofItem) bool {
			return testName(prev, proof.ReadTestsRow(prev.Meta)) == name
		})
		byGroup[group] = append(rows, item)
	}
	var b strings.Builder
	b.WriteString("<table>\n<tr><th>Test</th><th>Passed</th><th>Failed</th><th>Skipped</th><th>Notes</th><th>Commit</th></tr>\n")
	for _, group := range proof.TestGroups {
		if len(byGroup[group]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "<tr><td colspan=\"6\"><b>%s</b></td></tr>\n", testGroupTitles[group])
		for _, item := range byGroup[group] {
			b.WriteString(testRow(in, item))
		}
	}
	b.WriteString("</table>")
	return section("Tests", b.String())
}

// testGroup is a tests item's section: its group, else app for a single
// check and unit for a suite.
func testGroup(meta map[string]any) string {
	row := proof.ReadTestsRow(meta)
	switch {
	case row.Group != "":
		return row.Group
	case row.Check != "":
		return proof.TestGroupApp
	default:
		return proof.TestGroupUnit
	}
}

func testRow(in PRBodyInput, item proof.ProofItem) string {
	row := proof.ReadTestsRow(item.Meta)
	var passed, failed, skipped string
	switch row.Check {
	case proof.CheckPass:
		passed = badge("Pass", colorGreen, "Pass")
	case proof.CheckFail:
		failed = badge("Fail", colorRed, "Fail")
	default:
		counts := testCounts(item)
		passed = countBadge(counts, "passed", colorGreen, false)
		failed = countBadge(counts, "failed", colorRed, false)
		skipped = countBadge(counts, "skipped", colorGrey, true)
	}
	return fmt.Sprintf("<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>\n",
		htmlText(testName(item, row)), passed, failed, skipped, in.cellText(testNotes(item.Meta, row)), in.commitHTML(evidenceSHA(item)))
}

// titleCounts matches the counts a tests title gives, "Tests: 1550 passed,
// 0 failed, 9 skipped", the skipped part optional.
var titleCounts = regexp.MustCompile(`(?i)\b(\d+) passed, (\d+) failed(?:, (\d+) skipped)?\b`)

// testCounts is a run's passed, failed and skipped counts: its meta's,
// else the ones its title gives, for a run registered without them.
func testCounts(item proof.ProofItem) map[string]any {
	if !math.IsNaN(metaNumber(item.Meta, "passed")) || !math.IsNaN(metaNumber(item.Meta, "failed")) {
		return item.Meta
	}
	m := titleCounts.FindStringSubmatch(item.Title)
	if m == nil {
		return item.Meta
	}
	counts := map[string]any{}
	for i, key := range []string{"passed", "failed", "skipped"} {
		if n, err := strconv.Atoi(m[i+1]); err == nil {
			counts[key] = float64(n)
		}
	}
	return counts
}

// testName is a row's name: its name, else its title, unless the title only
// gives counts ("Tests: 41 passed"), when a suite is the full suite.
func testName(item proof.ProofItem, row proof.TestsRow) string {
	if name := inline(Clean(row.Name)); name != "" {
		return name
	}
	title := itemTitle(item)
	if strings.HasPrefix(strings.ToLower(title), "tests:") || title == string(proof.KindTests) {
		return "Full suite"
	}
	return title
}

// countBadge is a count as a coloured badge, or "" when the meta has no
// count; a zero shows only when zeroEmpty is false.
func countBadge(meta map[string]any, key, color string, zeroEmpty bool) string {
	n := metaNumber(meta, key)
	if math.IsNaN(n) || n < 0 || (zeroEmpty && n == 0) {
		return ""
	}
	count := fmt.Sprintf("%d", int64(n))
	return badge(count, color, count+" "+key)
}

// testNotes is a row's notes: the run's duration and coverage, its note,
// and the tests that failed.
func testNotes(meta map[string]any, row proof.TestsRow) string {
	var parts []string
	if d := metaNumber(meta, "duration_s"); !math.IsNaN(d) && d > 0 {
		parts = append(parts, fmt.Sprintf("%.1fs", d))
	}
	if pct := metaNumber(meta, "coverage_pct"); !math.IsNaN(pct) {
		coverage := fmt.Sprintf("%.1f%% coverage", pct)
		if delta := metaNumber(meta, "coverage_delta_pct"); !math.IsNaN(delta) && math.Abs(delta) >= 0.05 {
			coverage += fmt.Sprintf(" (%+.1f)", delta)
		}
		parts = append(parts, coverage)
	}
	if note := inline(Clean(row.Note)); note != "" {
		parts = append(parts, strings.TrimSuffix(note, "."))
	}
	if names := failingNames(meta); len(names) > 0 {
		failing := "failing: " + strings.Join(names[:min(len(names), maxFailingNames)], ", ")
		if extra := len(names) - maxFailingNames; extra > 0 {
			failing += fmt.Sprintf(" and %d more", extra)
		}
		parts = append(parts, failing)
	}
	notes := strings.Join(parts, ", ")
	if notes != "" {
		notes = strings.ToUpper(notes[:1]) + notes[1:]
	}
	return notes
}

// failingNames are the names of a run's failed tests, as code.
func failingNames(meta map[string]any) []string {
	raw, _ := meta["failures"].([]any)
	var out []string
	for _, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if name := strings.ReplaceAll(metaString(m, "name"), "`", "'"); name != "" {
			out = append(out, "`"+inline(name)+"`")
		}
	}
	return out
}
