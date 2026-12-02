package delivery

import (
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/proof"
)

// sequenceTables arranges the sequence groups into tables of one row per
// sequence. A group whose rows each hold one step, no two the same step,
// is one sequence whose steps each named their own moment as the screen:
// it becomes one row, labelled by the group, each step's moment in its
// image's alt text. Such groups share one table, in the place of the
// first: named by the "<name>: " their names all start with, each row by
// the rest, else "Sequence" with each row the whole group name. A group
// with a row of several steps is a table of its own, a row per screen.
func sequenceTables(groups []*shotGroup) []*shotGroup {
	var out []*shotGroup
	var merged []*shotRow
	mergedAt := -1
	for _, g := range groups {
		row, ok := oneSequence(g)
		if !ok {
			out = append(out, g)
			continue
		}
		if mergedAt < 0 {
			mergedAt = len(out)
			out = append(out, nil)
		}
		merged = append(merged, row)
	}
	if mergedAt < 0 {
		return out
	}
	table := &shotGroup{rows: merged}
	prefix, _, found := strings.Cut(merged[0].screen, ": ")
	for _, r := range merged {
		if p, rest, ok := strings.Cut(r.screen, ": "); !ok || p != prefix || strings.TrimSpace(rest) == "" {
			found = false
		}
	}
	if found {
		table.name = prefix
		for _, r := range merged {
			rest := strings.TrimSpace(strings.TrimPrefix(r.screen, prefix+": "))
			r.screen = strings.ToUpper(rest[:1]) + rest[1:]
		}
	}
	out[mergedAt] = table
	return out
}

// oneSequence is g as one row when it is one sequence, its steps spread
// over rows of one step each: the row is labelled by the group.
func oneSequence(g *shotGroup) (*shotRow, bool) {
	if len(g.rows) < 2 || g.name == "" {
		return nil, false
	}
	row := &shotRow{screen: g.name, steps: map[int]*shot{}}
	for _, r := range g.rows {
		if len(r.steps) != 1 {
			return nil, false
		}
		for step, s := range r.steps {
			if row.steps[step] != nil {
				return nil, false
			}
			row.steps[step] = s
		}
	}
	return row, true
}

// sequenceTable is <Group> (<side>) | Step 1 | ... | Step N | Result: frames
// of one moment after another, which have no main and branch pair, a row
// per sequence. The Result is the last step's verdict.
func (in PRBodyInput) sequenceTable(g *shotGroup) (string, int) {
	steps := 0
	allMain := true
	for _, r := range g.rows {
		for step, s := range r.steps {
			steps = max(steps, step)
			if s.meta.Side != proof.SideMain {
				allMain = false
			}
		}
	}
	name := g.name
	if name == "" {
		name = "Sequence"
	}
	side := "branch"
	if allMain {
		side = "main"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<table>\n<tr><th>%s (%s)</th>", htmlText(name), side)
	for step := 1; step <= steps; step++ {
		fmt.Fprintf(&b, `<th width="%d">Step %d</th>`, ImageColumn, step)
	}
	b.WriteString("<th>Result</th></tr>\n")
	count := 0
	for _, r := range g.rows {
		fmt.Fprintf(&b, "<tr><td>%s</td>", htmlText(r.screen))
		for step := 1; step <= steps; step++ {
			b.WriteString("<td>")
			if s := r.steps[step]; s != nil {
				b.WriteString(img(s.media, shotAlt(s, r.screen), ImageColumn, ImageHeight))
				count++
			}
			b.WriteString("</td>")
		}
		fmt.Fprintf(&b, "<td>%s</td></tr>\n", in.rowResult(r))
	}
	b.WriteString("</table>")
	return b.String(), count
}
