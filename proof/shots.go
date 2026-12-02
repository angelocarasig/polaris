package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Screenshot sides: the build a shot was taken on.
const (
	SideMain   = "main"
	SideBranch = "branch"
)

// Screenshot results, each a badge in the PR body's Result column.
const (
	ResultIdentical       = "identical"
	ResultMinorDifference = "minor-difference"
	ResultExistingBug     = "existing-bug"
	ResultWorks           = "works"
	ResultChanged         = "changed"
	ResultBroken          = "broken"
)

// ShotResults lists every screenshot result.
var ShotResults = []string{ResultIdentical, ResultMinorDifference, ResultExistingBug, ResultWorks, ResultChanged, ResultBroken}

// SectionPerformance puts a screenshot in the PR body's Performance
// section, as a profiler's capture of a measuring tool such as Instruments.
// A shot with no section is in the Screenshots section.
const SectionPerformance = "performance"

// Test groups, each a section of the PR body's tests table.
const (
	TestGroupUnit = "unit"
	TestGroupUI   = "ui"
	TestGroupApp  = "app"
)

// TestGroups lists every test group, in the order the PR body shows them.
var TestGroups = []string{TestGroupUnit, TestGroupUI, TestGroupApp}

// Check outcomes of a tests item that is one pass or fail check.
const (
	CheckPass = "pass"
	CheckFail = "fail"
)

const (
	// MaxShotLabel caps a screen or group name.
	MaxShotLabel = 80
	// MaxShotNote caps a screenshot's or test row's note.
	MaxShotNote = 240
	// MaxShotStep is the most frames one sequence may have.
	MaxShotStep = 8
)

// ShotMeta is a screenshot's meta: where its row goes in the PR body.
//
// A shot is either one side of a pair, the same screen on main and on the
// branch (Side), or one frame of a sequence (Step), such as a scroll caught
// at three moments. Screen names the pair's or the sequence's row, and Group
// the section it sits in: a section row of the pairs table, or for a
// sequence its own table. Result and Note are the row's verdict; one shot of
// the row carries them. Commit is the commit the shot's build was made
// from, when that is not the commit the item was registered at: a main
// shot's base commit. Section is SectionPerformance for a pair the
// Performance section shows, such as Instruments on the base and on head,
// and empty for the Screenshots section.
type ShotMeta struct {
	Screen  string `json:"screen"`
	Group   string `json:"group"`
	Side    string `json:"side"`
	Step    int    `json:"step"`
	Result  string `json:"result"`
	Note    string `json:"note"`
	Commit  string `json:"commit"`
	Section string `json:"section"`
}

// shotKeys are the meta keys ShotMeta reads.
var shotKeys = []string{"screen", "group", "side", "step", "result", "note", "commit", "section"}

// HasShotMeta reports whether meta sets any screenshot field.
func HasShotMeta(meta map[string]any) bool {
	for _, key := range shotKeys {
		if _, ok := meta[key]; ok {
			return true
		}
	}
	return false
}

// ReadShotMeta reads a screenshot's meta as Add stored it. Fields of the
// wrong type read as empty.
func ReadShotMeta(meta map[string]any) ShotMeta {
	shot := ShotMeta{
		Screen:  metaText(meta, "screen"),
		Group:   metaText(meta, "group"),
		Side:    metaText(meta, "side"),
		Result:  metaText(meta, "result"),
		Note:    metaText(meta, "note"),
		Commit:  metaText(meta, "commit"),
		Section: metaText(meta, "section"),
	}
	if step, ok := meta["step"].(float64); ok && step == math.Trunc(step) {
		shot.Step = int(step)
	}
	return shot
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// CheckShotMeta checks a screenshot's meta. A shot with none of the fields
// is valid: the PR body shows it on its own row. One that sets any must
// name its screen and be one side of a pair or one step of a sequence.
func CheckShotMeta(meta map[string]any) error {
	if !HasShotMeta(meta) {
		return nil
	}
	for _, key := range []string{"screen", "group", "side", "result", "note", "commit", "section"} {
		if v, ok := meta[key]; ok {
			if _, isString := v.(string); !isString {
				return fmt.Errorf("screenshot meta %s is not a string", key)
			}
		}
	}
	if v, ok := meta["step"]; ok {
		step, isNumber := v.(float64)
		if !isNumber || step != math.Trunc(step) || step < 1 || step > MaxShotStep {
			return fmt.Errorf("screenshot meta step %v is not a whole number from 1 to %d", v, MaxShotStep)
		}
	}
	shot := ReadShotMeta(meta)
	if err := checkLabel("screen", shot.Screen, true); err != nil {
		return err
	}
	if err := checkLabel("group", shot.Group, false); err != nil {
		return err
	}
	switch shot.Side {
	case "", SideMain, SideBranch:
	default:
		return fmt.Errorf("screenshot meta side %q is not %q or %q", shot.Side, SideMain, SideBranch)
	}
	if shot.Side == "" && shot.Step == 0 {
		return errors.New(`screenshot meta has neither side nor step: give "side" ("main" or "branch") for one side of a pair, or "step" for a frame of a sequence`)
	}
	switch shot.Section {
	case "":
	case SectionPerformance:
		if shot.Side == "" {
			return fmt.Errorf(`screenshot meta section %q has no side: a performance shot is one side of a pair, "main" or "branch"`, shot.Section)
		}
	default:
		return fmt.Errorf("screenshot meta section %q is not %q: leave it out for the Screenshots section", shot.Section, SectionPerformance)
	}
	if shot.Result != "" && !slices.Contains(ShotResults, shot.Result) {
		return fmt.Errorf("screenshot meta result %q is not one of %s", shot.Result, strings.Join(ShotResults, ", "))
	}
	if err := checkNote(shot.Note); err != nil {
		return err
	}
	if shot.Commit != "" && !commitPattern.MatchString(shot.Commit) {
		return fmt.Errorf("screenshot meta commit %q is not a commit SHA (7 to 40 lowercase hex digits)", shot.Commit)
	}
	return nil
}

// TestsRow is the part of a tests item's meta that places it in the PR
// body's tests table: its section (Group), its row name, and for a single
// check its outcome.
type TestsRow struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	Check string `json:"check"`
	Note  string `json:"note"`
}

// ReadTestsRow reads a tests item's row fields. Fields of the wrong type
// read as empty.
func ReadTestsRow(meta map[string]any) TestsRow {
	return TestsRow{
		Group: metaText(meta, "group"),
		Name:  metaText(meta, "name"),
		Check: metaText(meta, "check"),
		Note:  metaText(meta, "note"),
	}
}

// CheckTestsMeta checks a tests item's meta: a run gives its passed and
// failed counts as numbers (the PR body's tests table shows them), a
// single check gives check instead; group is one of TestGroups, check is
// pass or fail, and name and note are one line.
func CheckTestsMeta(meta map[string]any) error {
	if _, isCheck := meta["check"]; !isCheck {
		for _, key := range []string{"passed", "failed"} {
			n, isNumber := meta[key].(float64)
			if !isNumber || n < 0 || n != math.Trunc(n) {
				return fmt.Errorf(`tests meta has no %s count: give {"passed": <n>, "failed": <n>, "skipped": <n>} with --meta-json (the test skill's register.sh does), or {"check": "pass"|"fail"} for a single check`, key)
			}
		}
	}
	for _, key := range []string{"group", "name", "check", "note"} {
		if v, ok := meta[key]; ok {
			if _, isString := v.(string); !isString {
				return fmt.Errorf("tests meta %s is not a string", key)
			}
		}
	}
	row := ReadTestsRow(meta)
	if row.Group != "" && !slices.Contains(TestGroups, row.Group) {
		return fmt.Errorf("tests meta group %q is not one of %s", row.Group, strings.Join(TestGroups, ", "))
	}
	switch row.Check {
	case "", CheckPass, CheckFail:
	default:
		return fmt.Errorf("tests meta check %q is not %q or %q", row.Check, CheckPass, CheckFail)
	}
	if err := checkLabel("name", row.Name, false); err != nil {
		return err
	}
	return checkNote(row.Note)
}

func checkLabel(key, value string, required bool) error {
	switch {
	case value == "" && required:
		return fmt.Errorf("meta has no %s", key)
	case strings.ContainsAny(value, "\r\n"):
		return fmt.Errorf("meta %s is more than one line", key)
	case utf8.RuneCountInString(value) > MaxShotLabel:
		return fmt.Errorf("meta %s is %d characters, over %d", key, utf8.RuneCountInString(value), MaxShotLabel)
	}
	return nil
}

func checkNote(note string) error {
	switch {
	case strings.ContainsAny(note, "\r\n"):
		return errors.New("meta note is more than one line: keep it to one short sentence")
	case utf8.RuneCountInString(note) > MaxShotNote:
		return fmt.Errorf("meta note is %d characters, over %d: keep it to one short sentence", utf8.RuneCountInString(note), MaxShotNote)
	}
	return nil
}

func metaText(meta map[string]any, key string) string {
	s, _ := meta[key].(string)
	return strings.TrimSpace(s)
}

// normalizeMeta round-trips meta through JSON, so numbers are float64 as
// the manifest stores them.
func normalizeMeta(meta map[string]any) (map[string]any, error) {
	if meta == nil {
		return nil, nil
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}
