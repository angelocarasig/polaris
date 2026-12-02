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
	// TraceWidth is how wide a tool window's capture, such as the cropped
	// Instruments timeline and stack trace, is shown in each of the Main and
	// Branch columns.
	TraceWidth = 400
)

// imageBox is the most an image in a table's image column may take.
type imageBox struct {
	column, height int
}

var screenBox = imageBox{ImageColumn, ImageHeight}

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
func isWide(media Media, box imageBox) bool {
	w, h := imageSize(media.Width, media.Height, box.column, box.height)
	return w > 0 && h < box.height
}

// rowHeight is the height both images of a pair take, so they line up:
// the lower of the two heights each fits the box at, or the box's height
// when neither size is known.
func rowHeight(box imageBox, media ...Media) int {
	height := 0
	for _, m := range media {
		if _, h := imageSize(m.Width, m.Height, box.column, box.height); h > 0 && (height == 0 || h < height) {
			height = h
		}
	}
	if height == 0 {
		return box.height
	}
	return height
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
		line += ": " + in.linkSHAs(caption)
	}
	line += in.commitRef(evidenceSHA(video))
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

// verdict is the row's result and note: from its branch shot, else any;
// of a sequence, from its last step that carries one.
func (r *shotRow) verdict() (result, note string) {
	for _, s := range r.shots() {
		if s.meta.Result != "" || s.meta.Note != "" {
			return s.meta.Result, s.meta.Note
		}
	}
	return "", ""
}

// shots is the row's shots in the order its verdict is looked for: the
// branch, a loose shot, main, then the steps from the last.
func (r *shotRow) shots() []*shot {
	var out []*shot
	for _, s := range []*shot{r.branch, r.alone, r.main} {
		if s != nil {
			out = append(out, s)
		}
	}
	for step := proof.MaxShotStep; step >= 1; step-- {
		if s := r.steps[step]; s != nil {
			out = append(out, s)
		}
	}
	return out
}

// branchShot is the row's branch shot, or its loose shot.
func (r *shotRow) branchShot() *shot {
	if r.branch != nil {
		return r.branch
	}
	return r.alone
}

// shotSHA is the commit a shot was taken at: its commit meta, else for a
// main shot the order's base, else the commit it was registered at.
func (in PRBodyInput) shotSHA(s *shot) string {
	switch {
	case s.meta.Commit != "":
		return s.meta.Commit
	case s.meta.Side == proof.SideMain && in.BaseSHA != "":
		return in.BaseSHA
	}
	return s.item.SHA
}

// sharedSHA is the one commit every shot was taken at, and true; or ""
// and false when they were taken at more than one. Two SHAs that the body
// links to the same commit count as one.
func (in PRBodyInput) sharedSHA(shots []*shot) (string, bool) {
	sha, key := "", ""
	for _, s := range shots {
		this := in.shotSHA(s)
		thisKey := strings.ToLower(this)
		if c, ok := in.commit(this); ok {
			thisKey = c.SHA
		}
		switch {
		case key == "":
			sha, key = this, thisKey
		case thisKey != key:
			return "", false
		}
	}
	return sha, true
}

// rowResult is a row's Result cell: its verdict, else a loose shot's
// caption as the note.
func (in PRBodyInput) rowResult(r *shotRow) string {
	result, note := r.verdict()
	if r.alone != nil && result == "" && note == "" {
		note = inline(Clean(r.alone.item.Caption))
	}
	return in.resultCell(result, note)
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

// shownScreenshots is the current screenshots the body shows, in manifest
// order.
//
// A shot with row meta stays until something replaces it: a later shot of
// the same place (section, group, screen, and side or step), or an item
// naming it in proof.MetaReplaces, which currentItems already dropped. So
// re-registering some pairs leaves the rest, such as a sequence, in place.
//
// Loose shots, without row meta, keep the older rule: of each stage's, only
// the last registering agent's, since a later run at the same commit is not
// superseded by commit; and none at all once any shot in the Screenshots
// section carries row meta, as they would each take a row of their own.
func shownScreenshots(current []proof.ProofItem) []proof.ProofItem {
	shots := ofKind(current, proof.KindScreenshot)
	latestLoose := map[string]string{}
	lastAt := map[string]int{}
	rowMeta := false
	for i, item := range shots {
		if !proof.HasShotMeta(item.Meta) {
			latestLoose[item.Stage] = item.AgentID
			continue
		}
		lastAt[shotPlace(item)] = i
		if proof.ReadShotMeta(item.Meta).Section == "" {
			rowMeta = true
		}
	}
	var out []proof.ProofItem
	for i, item := range shots {
		if !attachable(item.File) {
			continue
		}
		if proof.HasShotMeta(item.Meta) {
			if lastAt[shotPlace(item)] == i {
				out = append(out, item)
			}
			continue
		}
		if !rowMeta && item.AgentID == latestLoose[item.Stage] {
			out = append(out, item)
		}
	}
	return out
}

// shotPlace is where a shot with row meta sits in the body; a later shot
// of the same place takes it.
func shotPlace(item proof.ProofItem) string {
	m := proof.ReadShotMeta(item.Meta)
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d", m.Section, m.Group, m.Screen, m.Side, m.Step)
}

// bodyShots is the shown screenshots that were uploaded, with their row
// fields: those of the Screenshots section, and those of the Performance
// section.
func bodyShots(in PRBodyInput, current []proof.ProofItem) (screens, perf []*shot) {
	for _, item := range shownScreenshots(current) {
		media := in.Media[item.File]
		if strings.TrimSpace(media.URL) == "" {
			continue
		}
		s := &shot{item: item, meta: proof.ReadShotMeta(item.Meta), media: media}
		s.meta.Screen = inline(Clean(s.meta.Screen))
		s.meta.Group = inline(Clean(s.meta.Group))
		s.meta.Note = inline(Clean(s.meta.Note))
		if s.meta.Section == proof.SectionPerformance {
			perf = append(perf, s)
		} else {
			screens = append(screens, s)
		}
	}
	return screens, perf
}

// shotTables sorts shots into the pairs table's groups and the sequence
// tables, each in the order its first shot was registered. A later shot
// of the same place replaces an earlier one.
func shotTables(shots []*shot) (pairs, sequences []*shotGroup) {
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
	for _, s := range shots {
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

// resultCell is a badge, then the note under it, its commit SHAs linked.
// An Identical result is the badge alone: there is nothing to explain.
func (in PRBodyInput) resultCell(result, note string) string {
	var parts []string
	if b, ok := shotBadges[result]; ok {
		parts = append(parts, badge(b[0], b[1], b[0]))
	}
	if result == proof.ResultIdentical {
		return strings.Join(parts, "")
	}
	if note = in.cellText(note); note != "" {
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
	case s.meta.Step > 0 && s.meta.Screen != "" && s.meta.Screen != screen:
		// A step of a sequence whose steps each name their moment.
		return s.meta.Screen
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
func screenshotsSection(in PRBodyInput, shots []*shot) string {
	pairs, sequences := shotTables(shots)
	count := 0
	var tables []string
	if t, n := pairsTable(in, pairs, screenBox); n > 0 {
		tables = append(tables, t)
		count += n
	}
	for _, g := range sequenceTables(sequences) {
		t, n := in.sequenceTable(g)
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
// its commit. A table without main shots has no Main column. Each image
// fits box, and a pair's two images take the same height. It returns the
// table and how many images it holds.
func pairsTable(in PRBodyInput, groups []*shotGroup, box imageBox) (string, int) {
	hasMain := false
	var mains, branches []*shot
	for _, g := range groups {
		for _, r := range g.rows {
			if r.main != nil {
				hasMain = true
				mains = append(mains, r.main)
			}
			if b := r.branchShot(); b != nil {
				branches = append(branches, b)
			}
		}
	}
	mainSHA, mainShared := in.sharedSHA(mains)
	branchSHA, branchShared := in.sharedSHA(branches)
	columns := 3
	if hasMain {
		columns = 4
	}
	header := func(name, sha string) string {
		if link := in.commitHTML(sha); link != "" {
			name += " (" + link + ")"
		}
		return fmt.Sprintf(`<th width="%d">%s</th>`, box.column, name)
	}
	// image is a shot's <img>, with its own commit under it when its
	// column's shots were not all taken at one commit.
	image := func(s *shot, alt string, maxW, maxH int, shared bool) string {
		tag := img(s.media, alt, maxW, maxH)
		if !shared {
			if link := in.commitHTML(in.shotSHA(s)); link != "" {
				tag += "<br><sub>" + link + "</sub>"
			}
		}
		return tag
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
			branch := r.branchShot()
			fmt.Fprintf(&b, "<tr><td>%s</td>", htmlText(r.screen))
			switch {
			case hasMain && r.main == nil && branch != nil && isWide(branch.media, box):
				fmt.Fprintf(&b, `<td colspan="2" align="center">%s</td>`, image(branch, shotAlt(branch, r.screen), 2*box.column, box.height, branchShared))
				count++
			default:
				var media []Media
				for _, s := range []*shot{r.main, branch} {
					if s != nil {
						media = append(media, s.media)
					}
				}
				height := rowHeight(box, media...)
				if hasMain {
					b.WriteString("<td>")
					if r.main != nil {
						b.WriteString(image(r.main, shotAlt(r.main, r.screen), box.column, height, mainShared))
						count++
					}
					b.WriteString("</td>")
				}
				b.WriteString("<td>")
				if branch != nil {
					b.WriteString(image(branch, shotAlt(branch, r.screen), box.column, height, branchShared))
					count++
				}
				b.WriteString("</td>")
			}
			fmt.Fprintf(&b, "<td>%s</td></tr>\n", in.rowResult(r))
		}
	}
	b.WriteString("</table>")
	return b.String(), count
}
