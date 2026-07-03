package local

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/filex"
)

var (
	reSectionHeading = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	reTodoLine       = regexp.MustCompile(`^([0-9]+)\. \[([ xX])\] (.*)$`)
	reTag            = regexp.MustCompile(`#[A-Za-z0-9_-]+`)
	reEstimate       = regexp.MustCompile(`~(small|medium|large)`)
	rePlanRef        = regexp.MustCompile(`\[\[plans/([0-9]+-[^/]+)/overview\]\]`)
	// reNextID matches only a whole comment line, so an item's text can
	// never move the counter.
	reNextID = regexp.MustCompile(`^<!--\s*next-id:\s*([0-9]+)\s*-->\s*$`)
	reSpaces = regexp.MustCompile(`\s+`)
	// reRequestMarker is the indented line Create puts right under an item
	// it files, naming the create request.
	reRequestMarker = regexp.MustCompile(`^\s+<!--\s*polaris:request\s+([A-Za-z0-9._:-]+)\s*-->\s*$`)
)

// todo is one numbered checkbox line of todos.md, with the indented lines
// under it as its description.
type todo struct {
	key         string
	title       string
	description string
	done        bool
	tags        []string
	section     string
	estimate    string
	// plan is the plan overview path relative to the project root.
	plan string
	// requestID is the create request that filed the item, from its
	// marker line; "" for items written by hand.
	requestID string
}

// todos is a parsed todos.md.
type todos struct {
	items []todo
	// nextID is the key the next added item takes: the next-id comment's
	// value, or one past the highest key when the comment is absent.
	nextID int
	// maxID is the highest numeric key in the file, or 0.
	maxID int
}

// readTodos parses the file at path. A missing file is an empty backlog.
func readTodos(path string) (todos, error) {
	lines, err := readLines(path)
	if errors.Is(err, os.ErrNotExist) {
		return todos{nextID: 1}, nil
	}
	if err != nil {
		return todos{}, err
	}
	return parseTodos(lines), nil
}

func parseTodos(lines []string) todos {
	var (
		parsed      todos
		section     string
		maxID       int
		commentNext int
		// open is the index of the item whose description lines may
		// follow, or -1.
		open = -1
		desc []string
	)
	closeItem := func() {
		if open >= 0 {
			parsed.items[open].description = dedent(desc)
		}
		open, desc = -1, nil
	}
	for i, line := range lines {
		if open >= 0 && isDescriptionLine(line) {
			// Only the line right under the item can be its request
			// marker, so description text can never claim one.
			if m := reRequestMarker.FindStringSubmatch(line); len(m) == 2 && i > 0 && reTodoLine.MatchString(lines[i-1]) {
				parsed.items[open].requestID = m[1]
				continue
			}
			desc = append(desc, line)
			continue
		}
		if open >= 0 && strings.TrimSpace(line) == "" {
			// A blank line belongs to the description only if more
			// indented lines follow; dedent drops trailing blanks.
			desc = append(desc, "")
			continue
		}
		closeItem()
		if m := reNextID.FindStringSubmatch(line); len(m) == 2 && commentNext == 0 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				commentNext = n
			}
		}
		if m := reSectionHeading.FindStringSubmatch(line); len(m) == 2 {
			section = strings.TrimSpace(m[1])
			continue
		}
		item, ok := parseTodoLine(line)
		if !ok {
			continue
		}
		item.section = section
		if n, err := strconv.Atoi(item.key); err == nil && n > maxID {
			maxID = n
		}
		parsed.items = append(parsed.items, item)
		open = len(parsed.items) - 1
	}
	closeItem()
	parsed.maxID = maxID
	parsed.nextID = maxID + 1
	if commentNext > 0 {
		parsed.nextID = commentNext
	}
	return parsed
}

// descriptionIndent is how far Create indents an item's description lines.
const descriptionIndent = "   "

// isDescriptionLine reports whether line continues the item above it: it is
// indented and not blank. An indented line can never be an item, a heading
// or the next-id comment, whose patterns all start at the first column.
func isDescriptionLine(line string) bool {
	if strings.TrimSpace(line) == "" {
		return false
	}
	return strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
}

// dedent joins description lines, removing the indent they share and any
// blank lines at the end.
func dedent(lines []string) string {
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	common := -1
	for _, line := range lines {
		if line == "" {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, " \t"))
		if common < 0 || n < common {
			common = n
		}
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		if len(line) >= common {
			out[i] = strings.TrimRight(line[common:], " \t")
		}
	}
	return strings.Join(out, "\n")
}

func parseTodoLine(line string) (todo, bool) {
	m := reTodoLine.FindStringSubmatch(line)
	if len(m) != 4 {
		return todo{}, false
	}
	raw := m[3]
	item := todo{
		key:  m[1],
		done: m[2] == "x" || m[2] == "X",
	}
	for _, tag := range reTag.FindAllString(raw, -1) {
		item.tags = append(item.tags, strings.TrimPrefix(tag, "#"))
	}
	if em := reEstimate.FindStringSubmatch(raw); len(em) == 2 {
		item.estimate = em[1]
	}
	if pm := rePlanRef.FindStringSubmatch(raw); len(pm) == 2 {
		item.plan = ".polaris/brain/plans/" + pm[1] + "/overview.md"
	}
	title := reTag.ReplaceAllString(raw, "")
	title = reEstimate.ReplaceAllString(title, "")
	title = rePlanRef.ReplaceAllString(title, "")
	item.title = reSpaces.ReplaceAllString(strings.TrimSpace(title), " ")
	return item, true
}

// setChecked ticks or unticks the item with key in the file at path. It
// reports whether the item exists, and writes only when the mark changes.
func setChecked(path, key string, checked bool) (bool, error) {
	lines, err := readLines(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	mark := " "
	if checked {
		mark = "x"
	}
	found, changed := false, false
	for i, line := range lines {
		m := reTodoLine.FindStringSubmatch(line)
		if len(m) != 4 || m[1] != key {
			continue
		}
		found = true
		if isChecked := m[2] != " "; isChecked == checked {
			continue
		}
		lines[i] = key + ". [" + mark + "] " + m[3]
		changed = true
	}
	if !changed {
		return found, nil
	}
	return true, filex.WriteFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"))
}

func readLines(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	content = bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
	trimmed := strings.TrimSuffix(string(content), "\n")
	if trimmed == "" {
		return []string{}, nil
	}
	return strings.Split(trimmed, "\n"), nil
}
