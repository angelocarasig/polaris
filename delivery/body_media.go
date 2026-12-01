package delivery

import (
	"fmt"
	"math"
	"strings"

	"github.com/angelocarasig/polaris/proof"
)

// Image boxes, in pixels. A phone shot fits a column ImageColumn wide at
// ImageHeight tall, so every shot in a table has the same height; a wide
// shot with no main counterpart spans both image columns.
const (
	ImageHeight = 400
	ImageColumn = 200
	wideColumn  = 2 * ImageColumn
)

// imageSize fits an image of w by h pixels into a box maxW by maxH, keeping
// its shape. An unknown size is 0, 0.
func imageSize(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}

// img is an <img> tag for media sized into the box: both width and height
// when its size is known, so GitHub cannot shrink one image in a narrower
// column; only the box's width when it is not.
func img(media Media, alt string, maxW, maxH int) string {
	w, h := imageSize(media.Width, media.Height, maxW, maxH)
	if w == 0 {
		return fmt.Sprintf(`<img src="%s" alt="%s" width="%d">`, attr(media.URL), attr(alt), maxW)
	}
	return fmt.Sprintf(`<img src="%s" alt="%s" width="%d" height="%d">`, attr(media.URL), attr(alt), w, h)
}

// isWide reports whether media fills its column's width before its height.
func isWide(media Media) bool {
	w, h := imageSize(media.Width, media.Height, ImageColumn, ImageHeight)
	return w > 0 && h < ImageHeight
}

// demoVideo is the newest current video the body can show.
func demoVideo(current []proof.ProofItem) (proof.ProofItem, bool) {
	videos := ofKind(current, proof.KindVideo)
	for i := len(videos) - 1; i >= 0; i-- {
		if attachable(videos[i].File) {
			return videos[i], true
		}
	}
	return proof.ProofItem{}, false
}

// demoSection shows the newest current video, folded, alone in its
// paragraph so GitHub renders it as a player, with one caption line.
func demoSection(in PRBodyInput, current []proof.ProofItem) string {
	video, ok := demoVideo(current)
	media := in.Media[video.File]
	if !ok || strings.TrimSpace(media.URL) == "" {
		return ""
	}
	line := "**" + escapeEmphasis(itemTitle(video)) + "**"
	if caption := inline(Clean(video.Caption)); caption != "" {
		line += ": " + caption
	}
	line += in.commitRef(video.SHA)
	return section("Demo", fmt.Sprintf("<details>\n<summary>Show the demo</summary>\n\n%s\n\n%s\n\n</details>", strings.TrimSpace(media.URL), line))
}

// shot is one current screenshot with its row fields.
type shot struct {
	item  proof.ProofItem
	meta  proof.ShotMeta
	media Media
}

// shotRow is one row of a screenshots table: a screen and its shots.
type shotRow struct {
	screen       string
	main, branch *shot
	steps        map[int]*shot
	// alone is a shot registered without row fields.
	alone *shot
}

// verdict is the row's result and note: from its branch shot, else any.
func (r *shotRow) verdict() (result, note string) {
	for _, s := range r.shots() {
		if s.meta.Result != "" || s.meta.Note != "" {
			return s.meta.Result, s.meta.Note
		}
	}
	return "", ""
}

func (r *shotRow) shots() []*shot {
	var out []*shot
	for _, s := range []*shot{r.branch, r.alone, r.main} {
		if s != nil {
			out = append(out, s)
		}
	}
	for step := 1; step <= proof.MaxShotStep; step++ {
		if s := r.steps[step]; s != nil {
			out = append(out, s)
		}
	}
	return out
}

// shotGroup is a section of the pairs table, or one sequence table.
type shotGroup struct {
	name string
	rows []*shotRow
	at   map[string]*shotRow
}

func (g *shotGroup) row(screen string) *shotRow {
	if r, ok := g.at[screen]; ok {
		return r
	}
	r := &shotRow{screen: screen, steps: map[int]*shot{}}
	g.rows = append(g.rows, r)
	g.at[screen] = r
	return r
}

// shotTables sorts the current screenshots into the pairs table's groups
// and the sequence tables, each in the order its first shot was
// registered. A later shot of the same place replaces an earlier one.
func shotTables(in PRBodyInput, current []proof.ProofItem) (pairs, sequences []*shotGroup) {
	find := func(list *[]*shotGroup, name string) *shotGroup {
		for _, g := range *list {
			if g.name == name {
				return g
			}
		}
		g := &shotGroup{name: name, at: map[string]*shotRow{}}
		*list = append(*list, g)
		return g
	}
	var loose []*shot
	for _, item := range ofKind(current, proof.KindScreenshot) {
		media := in.Media[item.File]
		if !attachable(item.File) || strings.TrimSpace(media.URL) == "" {
			continue
		}
		s := &shot{item: item, meta: proof.ReadShotMeta(item.Meta), media: media}
		s.meta.Screen = inline(Clean(s.meta.Screen))
		s.meta.Group = inline(Clean(s.meta.Group))
		s.meta.Note = inline(Clean(s.meta.Note))
		switch {
		case s.meta.Screen == "":
			loose = append(loose, s)
		case s.meta.Step > 0:
			find(&sequences, s.meta.Group).row(s.meta.Screen).steps[s.meta.Step] = s
		case s.meta.Side == proof.SideMain:
			find(&pairs, s.meta.Group).row(s.meta.Screen).main = s
		default:
			find(&pairs, s.meta.Group).row(s.meta.Screen).branch = s
		}
	}
	if len(loose) > 0 {
		name := ""
		if len(pairs) > 0 {
			name = "Other screens"
		}
		g := find(&pairs, name)
		for _, s := range loose {
			// Each loose shot is a row of its own, even under a name
			// another row has.
			g.rows = append(g.rows, &shotRow{screen: screenName(s.item.Title), steps: map[int]*shot{}, alone: s})
		}
	}
	// Ungrouped rows sit above the first section row, where they read as
	// part of nothing else.
	for i, g := range pairs {
		if g.name == "" && i > 0 {
			copy(pairs[1:i+1], pairs[:i])
			pairs[0] = g
			break
		}
	}
	return pairs, sequences
}

// screenName turns a shot's title, often a screen-map id such as
// reader.main.overlay-shown, into plain words: "Overlay shown".
func screenName(title string) string {
	title = inline(Clean(title))
	if !strings.Contains(title, " ") {
		if i := strings.LastIndex(title, "."); i >= 0 && i < len(title)-1 {
			title = title[i+1:]
		}
		title = strings.NewReplacer("-", " ", "_", " ").Replace(title)
	}
	title = inline(title)
	if title == "" {
		return "Screenshot"
	}
	return strings.ToUpper(title[:1]) + title[1:]
}

// Screenshot result badges: label and colour.
var shotBadges = map[string][2]string{
	proof.ResultIdentical:       {"Identical", colorGreen},
	proof.ResultMinorDifference: {"Minor difference", colorBlue},
	proof.ResultExistingBug:     {"Existing bug", colorAmber},
	proof.ResultWorks:           {"Works", colorGreen},
	proof.ResultChanged:         {"Changed", colorRed},
	proof.ResultBroken:          {"Broken", colorRed},
}

// resultCell is a badge, then the note under it.
func resultCell(result, note string) string {
	var parts []string
	if b, ok := shotBadges[result]; ok {
		parts = append(parts, badge(b[0], b[1], b[0]))
	}
	if note = htmlText(note); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, "<br><br>")
}

// shotAlt is a shot's alt text: its caption, else what and where it is.
func shotAlt(s *shot, screen string) string {
	if caption := inline(Clean(s.item.Caption)); caption != "" {
		return caption
	}
	switch {
	case s.meta.Step > 0:
		return fmt.Sprintf("%s, step %d", screen, s.meta.Step)
	case s.meta.Side == proof.SideMain:
		return screen + " on main"
	default:
		return screen + " on the branch"
	}
}

// screenshotsSection shows the screenshots, folded: one table of main and
// branch pairs, sectioned by group, then one table per sequence group.
func screenshotsSection(in PRBodyInput, current []proof.ProofItem) string {
	pairs, sequences := shotTables(in, current)
	count := 0
	var tables []string
	if t, n := pairsTable(in, pairs); n > 0 {
		tables = append(tables, t)
		count += n
	}
	for _, g := range sequences {
		t, n := sequenceTable(g)
		tables = append(tables, t)
		count += n
	}
	if count == 0 {
		return ""
	}
	noun := "screenshots"
	if count == 1 {
		noun = "screenshot"
	}
	return section("Screenshots", fmt.Sprintf("<details>\n<summary>Show %d %s</summary>\n\n%s\n\n</details>",
		count, noun, strings.Join(tables, "\n\n")))
}

// pairsTable is Screen | Main | Branch | Result, each column header naming
// its commit. A table without main shots has no Main column. It returns
// the table and how many images it holds.
func pairsTable(in PRBodyInput, groups []*shotGroup) (string, int) {
	var mainSHA, branchSHA string
	hasMain := false
	for _, g := range groups {
		for _, r := range g.rows {
			if r.main != nil {
				hasMain = true
				if mainSHA == "" {
					mainSHA = r.main.meta.Commit
					if mainSHA == "" {
						mainSHA = in.BaseSHA
					}
				}
			}
			for _, s := range []*shot{r.branch, r.alone} {
				if s != nil && branchSHA == "" {
					branchSHA = s.meta.Commit
					if branchSHA == "" {
						branchSHA = s.item.SHA
					}
				}
			}
		}
	}
	columns := 3
	if hasMain {
		columns = 4
	}
	header := func(name, sha string) string {
		if link := in.commitHTML(sha); link != "" {
			name += " (" + link + ")"
		}
		return fmt.Sprintf(`<th width="%d">%s</th>`, ImageColumn, name)
	}
	var b strings.Builder
	b.WriteString("<table>\n<tr><th>Screen</th>")
	if hasMain {
		b.WriteString(header("Main", mainSHA))
	}
	b.WriteString(header("Branch", branchSHA) + "<th>Result</th></tr>\n")
	count := 0
	for _, g := range groups {
		if len(g.rows) == 0 {
			continue
		}
		if g.name != "" {
			fmt.Fprintf(&b, "<tr><td colspan=\"%d\"><b>%s</b></td></tr>\n", columns, htmlText(g.name))
		}
		for _, r := range g.rows {
			branch := r.branch
			if branch == nil {
				branch = r.alone
			}
			fmt.Fprintf(&b, "<tr><td>%s</td>", htmlText(r.screen))
			switch {
			case hasMain && r.main == nil && branch != nil && isWide(branch.media):
				fmt.Fprintf(&b, `<td colspan="2" align="center">%s</td>`, img(branch.media, shotAlt(branch, r.screen), wideColumn, ImageHeight))
				count++
			default:
				if hasMain {
					b.WriteString("<td>")
					if r.main != nil {
						b.WriteString(img(r.main.media, shotAlt(r.main, r.screen), ImageColumn, ImageHeight))
						count++
					}
					b.WriteString("</td>")
				}
				b.WriteString("<td>")
				if branch != nil {
					b.WriteString(img(branch.media, shotAlt(branch, r.screen), ImageColumn, ImageHeight))
					count++
				}
				b.WriteString("</td>")
			}
			result, note := r.verdict()
			if r.alone != nil && result == "" && note == "" {
				note = inline(Clean(r.alone.item.Caption))
			}
			fmt.Fprintf(&b, "<td>%s</td></tr>\n", resultCell(result, note))
		}
	}
	b.WriteString("</table>")
	return b.String(), count
}

// sequenceTable is <Group> (<side>) | Step 1 | ... | Step N | Result: frames
// of one moment after another, which have no main and branch pair.
func sequenceTable(g *shotGroup) (string, int) {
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
		result, note := r.verdict()
		fmt.Fprintf(&b, "<td>%s</td></tr>\n", resultCell(result, note))
	}
	b.WriteString("</table>")
	return b.String(), count
}
