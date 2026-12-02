package delivery

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/proof"
)

// metaPerf reads a perf item's meta in the shape proof.Add stored it; an
// unreadable one has no metrics.
func metaPerf(meta map[string]any) proof.PerfMeta {
	var perf proof.PerfMeta
	if data, err := json.Marshal(meta); err == nil {
		_ = json.Unmarshal(data, &perf)
	}
	return perf
}

// perfRow is one metric's final measurement and the item that holds it.
type perfRow struct {
	metric proof.PerfMetric
	item   proof.ProofItem
	perf   proof.PerfMeta
	label  string
}

// perfItems is the perf items whose metrics the body shows, in manifest
// order. Perf is superseded per metric, not per item: an item is left out
// only when a later item of the same stage measured one of its metrics
// again (a rerun of the same benchmark). A later item that measured other
// metrics, such as a check across a rebase, leaves it in, so a metric
// measured once stays.
func perfItems(items []proof.ProofItem) []proof.ProofItem {
	perf := ofKind(items, proof.KindPerf)
	names := make([]map[string]bool, len(perf))
	for i, item := range perf {
		names[i] = map[string]bool{}
		for _, m := range metaPerf(item.Meta).Metrics {
			names[i][m.Name] = true
		}
	}
	// A replaced item still re-ran the earlier ones it measured again; it
	// is left out itself, for what replaced it.
	replaced := proof.Replaced(items)
	var out []proof.ProofItem
	for i, item := range perf {
		rerun := replaced[item.ID]
		for j := i + 1; j < len(perf) && !rerun; j++ {
			if perf[j].Stage != item.Stage {
				continue
			}
			for name := range names[j] {
				if names[i][name] {
					rerun = true
					break
				}
			}
		}
		if !rerun {
			out = append(out, item)
		}
	}
	return out
}

// finalMetrics is each metric's last measurement across perfItems, in the
// order the metrics were first measured. Two metrics whose derived labels
// would read the same keep the run words their names carry, so "Idle CPU
// home" and "Idle CPU home (rebase)" stay apart.
func finalMetrics(items []proof.ProofItem) []perfRow {
	var order []string
	rows := map[string]perfRow{}
	runWords := map[string]string{}
	for _, item := range perfItems(items) {
		perf := metaPerf(item.Meta)
		for _, m := range perf.Metrics {
			if _, seen := rows[m.Name]; !seen {
				order = append(order, m.Name)
			}
			label, run := metricLabelWords(m)
			rows[m.Name] = perfRow{metric: m, item: item, perf: perf, label: label}
			runWords[m.Name] = run
		}
	}
	count := map[string]int{}
	for _, name := range order {
		count[strings.ToLower(rows[name].label)]++
	}
	out := make([]perfRow, 0, len(order))
	for _, name := range order {
		r := rows[name]
		if count[strings.ToLower(r.label)] > 1 && runWords[name] != "" {
			r.label += " (" + runWords[name] + ")"
		}
		out = append(out, r)
	}
	return out
}

// perfSection is the profiler's trace captures, folded, then one table of
// each metric's final number: Measure | Before | After | Change | Result,
// with how it was measured in dot points under it. Its metrics come from
// the whole manifest (see perfItems), its notes from current.
func perfSection(in PRBodyInput, current []proof.ProofItem, texts map[string]string, traces []*shot) string {
	body := perfTable(in, current, texts)
	if details := tracesDetails(in, traces); details != "" {
		body = strings.TrimRight(details, "\n") + "\n\n" + body
	}
	return section("Performance", body)
}

// tracesDetails is the profiler's captures of a measuring tool, such as
// the Instruments window on the base and on head, in a folded table.
func tracesDetails(in PRBodyInput, traces []*shot) string {
	pairs, _ := shotTables(traces)
	table, n := in.tracesTable(pairs)
	if n == 0 {
		return ""
	}
	return "<details>\n<summary>Show the Instruments traces</summary>\n\n" + table + "\n\n</details>\n"
}

// tracesTable reads left to right as the Screenshots table does: Screen |
// Main | Branch | Result, sectioned by group, each capture at TraceWidth
// with the commit it was taken at under it. The profile skill crops a
// capture to the timeline and the heaviest stack trace, so a pair fits
// side by side. It returns the table and how many images it holds.
func (in PRBodyInput) tracesTable(groups []*shotGroup) (string, int) {
	var b strings.Builder
	fmt.Fprintf(&b, "<table>\n<tr><th>Screen</th><th width=\"%d\">Main</th><th width=\"%d\">Branch</th><th>Result</th></tr>\n", TraceWidth, TraceWidth)
	count := 0
	for _, g := range groups {
		if len(g.rows) == 0 {
			continue
		}
		if g.name != "" {
			fmt.Fprintf(&b, "<tr><td colspan=\"4\"><b>%s</b></td></tr>\n", htmlText(g.name))
		}
		for _, r := range g.rows {
			cells := make([]string, 0, 2)
			for _, s := range []*shot{r.main, r.branchShot()} {
				if s == nil {
					cells = append(cells, "")
					continue
				}
				cell := img(s.media, shotAlt(s, r.screen), TraceWidth, TraceWidth)
				if link := in.commitHTML(in.shotSHA(s)); link != "" {
					cell += "<br>" + link
				}
				cells = append(cells, cell)
				count++
			}
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>\n", htmlText(r.screen), cells[0], cells[1], in.rowResult(r))
		}
	}
	b.WriteString("</table>")
	return b.String(), count
}

// perfTable is the metrics table and its footnote, or nothing without
// metrics.
func perfTable(in PRBodyInput, current []proof.ProofItem, texts map[string]string) string {
	rows := finalMetrics(in.Manifest.Items)
	if len(rows) == 0 {
		return ""
	}
	better := rows[0].metric.Better
	for _, r := range rows {
		if r.metric.Better != better {
			better = ""
		}
	}
	measure := "Measure"
	if better != "" {
		measure += " (" + better + " is better)"
	}
	notes := notesWords(current, texts)
	var b strings.Builder
	fmt.Fprintf(&b, "| %s | Before | After | Change | Result |\n|---|---|---|---|---|\n", measure)
	for _, r := range rows {
		name := r.label
		if better == "" {
			name += " (" + r.metric.Better + " is better)"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", cell(name), cell(perfValue(r.metric.Base, r.metric.Unit)),
			cell(perfValue(r.metric.Head, r.metric.Unit)), perfChange(r.metric.ChangePct), perfResultBadge(perfResult(r, notes)))
	}
	if points := perfFootnote(in, rows); len(points) > 0 {
		b.WriteString("\n")
		for _, p := range points {
			b.WriteString("- " + p + "\n")
		}
	}
	return b.String()
}

// perfResultBadge is a result as a coloured badge, as the Tests and
// Screenshots results are, with "(see Notes)" after it when a note covers
// it: green when better, red when worse, amber when within noise, grey
// when unchanged.
func perfResultBadge(result string) string {
	text, seeNotes := strings.CutSuffix(result, " (see Notes)")
	color := colorRed
	switch {
	case text == "No change":
		color = colorGrey
	case strings.HasSuffix(text, ", but within noise"):
		color = colorAmber
	case text == "Better" || text == "Faster":
		color = colorGreen
	}
	out := badge(text, color, text)
	if seeNotes {
		out += " (see Notes)"
	}
	return out
}

// perfValue is a rounded value with its unit: "484 ms", "12%".
func perfValue(v float64, unit string) string {
	unit = inline(unit)
	switch unit {
	case "":
		return Round(v)
	case "%":
		return Round(v) + "%"
	}
	return Round(v) + " " + unit
}

// perfChange is the change as a whole percent: "+11%", "0%".
func perfChange(pct *float64) string {
	if pct == nil {
		return ""
	}
	n := int64(math.Round(*pct))
	if n == 0 {
		return "0%"
	}
	return fmt.Sprintf("%+d%%", n)
}

// timeUnits are units a lower value of is faster.
var timeUnits = []string{"ns", "us", "ms", "s", "sec", "secs", "second", "seconds", "millisecond", "milliseconds", "min", "minutes"}

// perfResult is a metric's verdict in words, mentioning the notes when a
// note talks about it. A regression says plainly which way the number
// went: "Slower" for a time, else "Higher" or "Lower".
func perfResult(r perfRow, notes string) string {
	better, worse := "Better", "Worse"
	switch {
	case r.metric.Better == "lower" && slices.Contains(timeUnits, strings.ToLower(inline(r.metric.Unit))):
		better, worse = "Faster", "Slower"
	case r.metric.Better == "lower":
		worse = "Higher"
	case r.metric.Better == "higher":
		worse = "Lower"
	}
	m := r.metric
	overlap := len(m.BaseIQR) == 2 && len(m.HeadIQR) == 2 && m.BaseIQR[0] <= m.HeadIQR[1] && m.HeadIQR[0] <= m.BaseIQR[1]
	var result string
	switch m.Verdict {
	case proof.PerfImproved:
		result = better
	case proof.PerfRegressed:
		result = worse
		if overlap {
			result += ", but within noise"
		}
	case proof.PerfInconclusive:
		result = better + ", but within noise"
	default:
		result = "No change"
	}
	if result != "No change" && notes != "" && strings.Contains(notes, strings.ToLower(r.label)) {
		result += " (see Notes)"
	}
	return result
}

// notesWords is the current notes' titles and text, lower case, for
// finding which metrics a note talks about.
func notesWords(current []proof.ProofItem, texts map[string]string) string {
	var b strings.Builder
	for _, item := range ofKind(current, proof.KindQuality) {
		b.WriteString(item.Title + "\n" + texts[item.ID] + "\n")
	}
	return strings.ToLower(inline(b.String()))
}

// perfFootnote is the dot points under the table, in plain words: how each
// number was measured, what was compared, and when a change counts as none.
func perfFootnote(in PRBodyInput, rows []perfRow) []string {
	how := "Each number comes from " + perfRuns(rows) + ", before and after taken in turn."
	if stat := perfStatistic(rows); stat != "" {
		how = "Each number is the " + lowerFirst(stat) + " of " + perfRuns(rows) + ", before and after taken in turn."
	}
	points := []string{how}
	sources := perfSources(rows)
	if len(sources) == 1 {
		points = append(points, "Compared: "+in.perfCompared(sources[0][0])+".")
	} else {
		points = append(points, in.perfComparedEach(rows, sources)...)
	}
	if threshold := perfThreshold(rows); threshold != "" {
		points = append(points, threshold)
	}
	return points
}

// perfSources groups rows by the item that measured them, in the order of
// their first row.
func perfSources(rows []perfRow) [][]perfRow {
	var out [][]perfRow
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.item.ID]
		if !ok {
			i = len(out)
			at[r.item.ID] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], r)
	}
	return out
}

// perfCompared is the two commits r was measured at: "`main` [`abc1234`](url)
// vs this branch [`def5678`](url)". A commit the PR body cannot link, such
// as one a rebase replaced, reads as an earlier commit.
func (in PRBodyInput) perfCompared(r perfRow) string {
	base := in.BaseBranch
	if base == "" {
		base = "main"
	}
	before := "`" + code(base) + "`"
	if sha := r.perf.BaseSHA; sha != "" {
		c, ok := in.commit(sha)
		link := in.commitMarkdown(sha)
		switch {
		case ok && link != "" && c.InPR:
			before = "this branch at " + link
		case ok && link != "":
			before += " " + link
		default:
			before = "an earlier commit"
		}
	}
	after := "an earlier commit of this branch"
	if link := in.commitMarkdown(evidenceSHA(r.item)); link != "" {
		after = "this branch " + link
	}
	return before + " vs " + after
}

// perfComparedEach is one point per item the rows came from, when there is
// more than one: "<Metrics> compare <commits>.", the largest group last as
// "The rest compare <commits>.".
func (in PRBodyInput) perfComparedEach(rows []perfRow, sources [][]perfRow) []string {
	largest := 0
	for i, s := range sources {
		if len(s) > len(sources[largest]) {
			largest = i
		}
	}
	var points []string
	for i, s := range sources {
		if i == largest {
			continue
		}
		var labels []string
		for _, r := range s {
			labels = append(labels, shortLabel(rows, r))
		}
		points = append(points, upperFirst(joinWords(labels))+" compare "+in.perfCompared(s[0])+".")
	}
	return append(points, "The rest compare "+in.perfCompared(sources[largest][0])+".")
}

// upperFirst capitalises a point's first letter.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// joinWords is "a", "a and b", or "a, b and c".
func joinWords(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

var percentileToken = regexp.MustCompile(`(?i)\bp(\d{2})\b`)

// perfStatistic says what each number is: the item's statistic, else one
// read from a percentile in the metric names.
func perfStatistic(rows []perfRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		if stat := inline(Clean(rows[i].perf.Statistic)); stat != "" {
			return strings.TrimSuffix(stat, ".")
		}
	}
	for _, r := range rows {
		if m := percentileToken.FindStringSubmatch(r.metric.Name); m != nil {
			p := m[1]
			if p == "50" {
				return "Median (p50)"
			}
			var n int
			fmt.Sscanf(p, "%d", &n)
			return fmt.Sprintf("Slowest %d%% (p%s)", 100-n, p)
		}
	}
	return ""
}

func perfRuns(rows []perfRow) string {
	lo, hi := rows[0].metric.Runs, rows[0].metric.Runs
	for _, r := range rows {
		lo, hi = min(lo, r.metric.Runs), max(hi, r.metric.Runs)
	}
	if lo == hi {
		return fmt.Sprintf("%d runs a side", lo)
	}
	return fmt.Sprintf("%d to %d runs a side", lo, hi)
}

// perfThreshold says which change counts as no change: the threshold most
// metrics share, then the metrics with another one.
func perfThreshold(rows []perfRow) string {
	var order []string
	byThreshold := map[string][]string{}
	for _, r := range rows {
		if r.metric.ThresholdPct == nil {
			continue
		}
		t := Round(*r.metric.ThresholdPct) + "%"
		if _, ok := byThreshold[t]; !ok {
			order = append(order, t)
		}
		byThreshold[t] = append(byThreshold[t], shortLabel(rows, r))
	}
	if len(order) == 0 {
		return ""
	}
	common := order[0]
	for _, t := range order {
		if len(byThreshold[t]) > len(byThreshold[common]) {
			common = t
		}
	}
	line := "A change under " + common + " counts as no change"
	var others []string
	for _, t := range order {
		if t != common {
			others = append(others, t+" for "+joinWords(byThreshold[t]))
		}
	}
	if len(others) > 0 {
		line += " (" + strings.Join(others, "; ") + ")"
	}
	return line + "."
}

// shortLabel is a metric's label without the words every label starts
// with, lower case: "scroll" for "Reader scroll" beside "Reader first
// page".
func shortLabel(rows []perfRow, r perfRow) string {
	words := strings.Fields(r.label)
	common := len(words)
	for _, other := range rows {
		ow := strings.Fields(other.label)
		n := 0
		for n < len(words) && n < len(ow) && strings.EqualFold(words[n], ow[n]) {
			n++
		}
		common = min(common, n)
	}
	if common >= len(words) || len(rows) < 2 {
		common = 0
	}
	short := strings.Join(words[common:], " ")
	return lowerFirst(short)
}

// lowerFirst lower-cases a phrase's first word unless it is an acronym.
func lowerFirst(s string) string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return s
	}
	if !isAcronym(words[0]) {
		words[0] = strings.ToLower(words[0])
	}
	return strings.Join(words, " ")
}

func isAcronym(word string) bool {
	return len(word) > 1 && strings.ToUpper(word) == word && strings.ToLower(word) != word
}

// code makes s safe inside an inline code span.
func code(s string) string {
	return strings.ReplaceAll(inline(s), "`", "'")
}
