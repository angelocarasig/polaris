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

// finalMetrics is each metric's last measurement across the current perf
// items, in the order the metrics were first measured.
func finalMetrics(current []proof.ProofItem) []perfRow {
	var order []string
	rows := map[string]perfRow{}
	for _, item := range ofKind(current, proof.KindPerf) {
		perf := metaPerf(item.Meta)
		for _, m := range perf.Metrics {
			if _, seen := rows[m.Name]; !seen {
				order = append(order, m.Name)
			}
			rows[m.Name] = perfRow{metric: m, item: item, perf: perf, label: metricLabel(m)}
		}
	}
	out := make([]perfRow, 0, len(order))
	for _, name := range order {
		out = append(out, rows[name])
	}
	return out
}

// perfSection is one table of each metric's final number: Measure |
// Before | After | Change | Result, with how it was measured in one small
// line under it, then the profiler's trace captures, folded.
func perfSection(in PRBodyInput, current []proof.ProofItem, texts map[string]string, traces []*shot) string {
	body := perfTable(in, current, texts)
	if details := tracesDetails(in, traces); details != "" {
		body += "\n" + details
	}
	return section("Performance", body)
}

// tracesDetails is the profiler's captures of a measuring tool, such as
// the Instruments window on the base and on head, in a folded pairs table
// sized for wide windows.
func tracesDetails(in PRBodyInput, traces []*shot) string {
	pairs, _ := shotTables(traces)
	table, n := pairsTable(in, pairs, traceBox)
	if n == 0 {
		return ""
	}
	return "<details>\n<summary>Show the Instruments traces</summary>\n\n" + table + "\n\n</details>\n"
}

// perfTable is the metrics table and its footnote, or nothing without
// metrics.
func perfTable(in PRBodyInput, current []proof.ProofItem, texts map[string]string) string {
	rows := finalMetrics(current)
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
			cell(perfValue(r.metric.Head, r.metric.Unit)), perfChange(r.metric.ChangePct), cell(perfResult(r, notes)))
	}
	if line := perfFootnote(in, rows); line != "" {
		b.WriteString("\n<sub>" + line + "</sub>\n")
	}
	return b.String()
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
// note talks about it.
func perfResult(r perfRow, notes string) string {
	better, worse := "Better", "Worse"
	if r.metric.Better == "lower" && slices.Contains(timeUnits, strings.ToLower(inline(r.metric.Unit))) {
		better, worse = "Faster", "Slower"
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

// perfFootnote is the line under the table: what each number is, the runs,
// the commits compared, the threshold and the middle-half spreads.
func perfFootnote(in PRBodyInput, rows []perfRow) string {
	last := rows[len(rows)-1]
	var first []string
	if stat := perfStatistic(rows); stat != "" {
		first = append(first, stat)
	}
	first = append(first, perfRuns(rows))
	base := in.BaseBranch
	if base == "" {
		base = "main"
	}
	compared := "`" + code(base) + "`"
	if link := in.commitMarkdown(last.perf.BaseSHA); link != "" {
		compared += " " + link
	}
	compared += " vs this branch"
	if link := in.commitMarkdown(last.item.SHA); link != "" {
		compared += " " + link
	}
	first = append(first, compared)
	sentences := []string{strings.Join(first, ", ") + "."}
	if threshold := perfThreshold(rows); threshold != "" {
		sentences = append(sentences, threshold)
	}
	if spread := perfSpread(rows); spread != "" {
		sentences = append(sentences, spread)
	}
	return strings.Join(sentences, " ")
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
		return fmt.Sprintf("%d runs each", lo)
	}
	return fmt.Sprintf("%d to %d runs each", lo, hi)
}

func perfThreshold(rows []perfRow) string {
	var thresholds []string
	same := true
	for _, r := range rows {
		if r.metric.ThresholdPct == nil {
			continue
		}
		t := Round(*r.metric.ThresholdPct) + "%"
		if len(thresholds) > 0 && !strings.HasPrefix(thresholds[0], t+" ") {
			same = false
		}
		thresholds = append(thresholds, t+" for "+shortLabel(rows, r))
	}
	switch {
	case len(thresholds) == 0:
		return ""
	case same:
		return "A change under " + strings.SplitN(thresholds[0], " ", 2)[0] + " counts as no change."
	default:
		return "A change under the threshold counts as no change: " + strings.Join(thresholds, ", ") + "."
	}
}

// perfSpread lists each metric's middle half of runs, before and after.
func perfSpread(rows []perfRow) string {
	var parts []string
	for _, r := range rows {
		m := r.metric
		if len(m.BaseIQR) != 2 || len(m.HeadIQR) != 2 {
			continue
		}
		before := perfRange(m.BaseIQR, m.Unit)
		after := perfRange(m.HeadIQR, m.Unit)
		spread := before + " before, " + after + " after"
		if before == after {
			spread = before + " before and after"
		}
		if len(rows) > 1 {
			spread = shortLabel(rows, r) + " " + spread
		}
		parts = append(parts, spread)
	}
	if len(parts) == 0 {
		return ""
	}
	return "Middle-half spread: " + strings.Join(parts, "; ") + "."
}

// perfRange is "461 to 518 ms".
func perfRange(span []float64, unit string) string {
	return Round(span[0]) + " to " + perfValue(span[1], unit)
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

// labelNoise is what metric names carry that a reader's label does not:
// statistics, units and directions.
var labelNoise = regexp.MustCompile(`(?i)\b(?:p\d{2}|median|mean|avg|average|ms|msec|secs?|seconds|us|ns|mb|kb|gb|fps|lower is better|higher is better)\b|%`)

// metricLabel is a metric's name for a reader: its label, else its name
// without brackets, statistics, units or directions, in sentence case:
// "Reader First Page p95 (ms, lower is better)" is "Reader first page".
func metricLabel(m proof.PerfMetric) string {
	if label := inline(Clean(m.Label)); label != "" {
		return label
	}
	name := m.Name
	for {
		open := strings.IndexAny(name, "([")
		if open < 0 {
			break
		}
		end := strings.IndexAny(name[open:], ")]")
		if end < 0 {
			name = name[:open]
			break
		}
		name = name[:open] + " " + name[open+end+1:]
	}
	name = strings.NewReplacer("_", " ", "-", " ", ".", " ", "/", " ").Replace(name)
	name = labelNoise.ReplaceAllString(name, " ")
	words := strings.Fields(name)
	if len(words) == 0 {
		return inline(m.Name)
	}
	for i, w := range words {
		switch {
		case isAcronym(w):
		case i == 0:
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		default:
			words[i] = strings.ToLower(w)
		}
	}
	return strings.Join(words, " ")
}

// code makes s safe inside an inline code span.
func code(s string) string {
	return strings.ReplaceAll(inline(s), "`", "'")
}
