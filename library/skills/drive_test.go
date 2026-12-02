package skills_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/state"
)

// TestDriveContract pins what the drive skill must tell the driver: it
// edits no product code, keeps its plan and append-only log, briefs every
// agent with a goal and criteria, checks in with watch, ranks steers above
// its plan, follows the pipeline and its roles' models, stays within the
// caps, leaves simulators to polaris sim, escalates rather than patches,
// re-enters on rework and finishes with polaris order ready.
func TestDriveContract(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("drive", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, needle := range []string{
		"**You never edit product code**",
		"`plan.md`: yours", "`log.md`: yours, append-only",
		"Every agent gets a goal and criteria", "--goal", "--criterion",
		"`polaris agent watch`", "Polaris keeps your place between calls",
		"as one Bash call with `timeout: 600000`", "**nothing_changed:** call `polaris agent watch` again",
		"**A steer outranks `plan.md`.**",
		"| 1 | gatherer | `gather` | claude-opus-5-5 | low |",
		"| 5 | pilot ‖ tester ‖ profiler | `pilot`, `test`, `profile` | claude-sonnet-5-5 | medium, low, medium |",
		"| 6 | scribe | `scribe` | claude-haiku-5-5 | low |", "| 7 | chronicler | `chronicle` | claude-haiku-5-5 | low |",
		"Polaris sets each role's model and effort, as above: never pass `--model` or `--effort`",
		"`verify.sh`: yours", "**After step 1, write `verify.sh`**", "Every teacher, student and tester runs exactly it",
		"`until polaris sim acquire --wait >/dev/null; do [ $? -eq 3 ] || exit 1; done`", "$(polaris sim mine --json | jq -r .udid)",
		"`verify: <passed> passed, <failed> failed`", "never from a grep of the log",
		"The baseline is `verify.sh`'s own total, never a count from another run", "polaris job wait baseline",
		"check its `verify.sh` total against the last accepted total", "An unexplained drop is an unmet criterion",
		"**A teacher with no student 10 minutes after it started**",
		"one `--input` flag per path, `--input \"$A\" --input \"$B\"`, never one quoted list",
		"**The profiler runs alone:**", "start them in the order you need their proof",
		"`corrections.md` and the scribe's report as `--input`s, always",
		"| 2 | reviewer | `review-design` |",
		"| 3 | teacher ⇄ student | `tutor`, `learn` | claude-opus-5-5, claude-haiku-5-5 | medium, low |",
		"| 4 | auditor ‖ reviewer | `audit`, `review-code` |",
		"| 5 | pilot ‖ tester ‖ profiler | `pilot`, `test`, `profile` |",
		"| 6 | scribe | `scribe` |", "| 7 | chronicler | `chronicle` |",
		"at most 3 work units",
		"Polaris refuses a 7th live agent", "`polaris sim`",
		"**\"It would be a larger change\" is a stop sign",
		"`rework round N`", "`re-prove after rebase`", "`steer in review · round N`",
		"**The PR's Summary is yours:**", `{"section":"summary"}`,
		"Re-prove only what the rebase changed under it, never the whole of step 5 again", "**No overlap:** the tester's run is the whole re-prove",
		"Start one teacher per work unit", "the teacher starts its own student", "A pair counts as 2 of your 6 agents",
		"`polaris agent merge <student>`", "`polaris agent discard <id>`",
		"**If `plan.md` or `log.md` already exist, carry on from them**", "`polaris agent status`",
		"run step 6, then step 7", "`polaris order ready`",
		"a guard against mistakes between cooperating agents, not security",
		"`corrections.md`",
		"**Before order ready:** if the chronicler committed anything but markdown, run the tester again",
		"Polaris refuses order ready while the latest test results are stale at the head",
		"reopen the student whose branch conflicted",
		"to merge the order branch into its sub-branch, resolve, commit and report",
		"**A fix round reopens the original pair's teacher**",
		"Spawn a fresh pair only when the original agents failed or were discarded",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("drive/SKILL.md no longer contains %q", needle)
		}
	}
	// Reopening keeps an agent's context and sub-branch, which is why it
	// exists: the skill must not forbid it.
	// The profiler timed beside a pilot's capture, and a skipped
	// chronicler left a run unreflected.
	for _, gone := range []string{"Don't steer a finished agent", "spawn a student on the order branch to run `git merge",
		"All three run at once", "With no corrections, skip it"} {
		if strings.Contains(text, gone) {
			t.Errorf("drive/SKILL.md still says %q", gone)
		}
	}
}

// TestDrivePipelineKeepsOneWriterOnTheOrderBranch reads the drive
// pipeline table the way the loop will judge it: the roles a step runs
// side by side (‖) that sit on the order branch may include at most one
// code writer, by the loop's own state.WritesCode, since Polaris refuses a
// second writer there. A driver following the table must never be
// refused.
func TestDrivePipelineKeepsOneWriterOnTheOrderBranch(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("drive", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, line := range strings.Split(string(data), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 8 || !strings.Contains(cells[2], "‖") {
			continue
		}
		rows++
		onOrder, err := orderBranchRoles(cells[2], cells[6])
		if err != nil {
			t.Fatalf("step %s: %v", strings.TrimSpace(cells[1]), err)
		}
		var writers []string
		for _, role := range onOrder {
			if state.WritesCode(role) {
				writers = append(writers, role)
			}
		}
		if len(writers) > 1 {
			t.Errorf("step %s runs writers %v side by side on the order branch; Polaris refuses the second: put all but one on `sub`",
				strings.TrimSpace(cells[1]), writers)
		}
	}
	if rows == 0 {
		t.Fatal("no step in the drive pipeline runs roles side by side")
	}
}

// TestOrderBranchRolesRejectsWhatItCannotRead keeps the writer check from
// passing on a branch cell it misread: every segment must say where its
// roles run, on order or `sub`, and must place each of the row's roles
// once, and no other role.
func TestOrderBranchRolesRejectsWhatItCannotRead(t *testing.T) {
	const roles = "pilot ‖ tester ‖ profiler"
	for _, tt := range []struct {
		branch string
		want   []string
	}{
		{"order", []string{"pilot", "tester", "profiler"}},
		{"pilot, tester on `sub`; profiler on order", []string{"profiler"}},
		{"pilot, tester, profiler on `sub`", nil},
	} {
		got, err := orderBranchRoles(roles, tt.branch)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("orderBranchRoles(%q) = %v, %v; want %v", tt.branch, got, err, tt.want)
		}
	}
	for _, branch := range []string{
		"pilot, tester in `sub`; profiler on order",
		"pilot, tester on main; profiler on order",
		"pilot on `sub`; profiler on order",
		"pilot, tester on `sub`; profiler, scribe on order",
		"pilot, tester on `sub`; tester, profiler on order",
		"sub",
		"",
	} {
		if got, err := orderBranchRoles(roles, branch); err == nil {
			t.Errorf("orderBranchRoles(%q) = %v, want an error", branch, got)
		}
	}
}

// orderBranchRoles is the roles a row puts on the order branch. The
// branch cell is "order" for all of them, or segments such as "pilot,
// tester on `sub`; profiler on order". A cell it cannot read, or one that
// leaves a role out, places one twice or names one the row lacks, is an
// error.
func orderBranchRoles(rolesCell, branchCell string) ([]string, error) {
	roles := strings.FieldsFunc(rolesCell, func(r rune) bool { return r == '‖' || r == ' ' })
	branch := strings.TrimSpace(branchCell)
	if branch == "order" {
		return roles, nil
	}
	placed := map[string]bool{}
	var onOrder []string
	for _, segment := range strings.Split(branch, ";") {
		names, where, ok := strings.Cut(strings.TrimSpace(segment), " on ")
		if !ok {
			return nil, fmt.Errorf("branch segment %q says no branch: want \"<roles> on order\" or \"<roles> on `sub`\"", segment)
		}
		where = strings.Trim(where, "` ")
		if where != "order" && where != "sub" {
			return nil, fmt.Errorf("branch segment %q names branch %q: want order or sub", segment, where)
		}
		for _, name := range strings.Split(names, ",") {
			name = strings.TrimSpace(name)
			if !slices.Contains(roles, name) || placed[name] {
				return nil, fmt.Errorf("branch segment %q places %q, which is not one of %v or is placed twice", segment, name, roles)
			}
			placed[name] = true
			if where == "order" {
				onOrder = append(onOrder, name)
			}
		}
	}
	if len(placed) != len(roles) {
		return nil, fmt.Errorf("branch cell %q places %d of the roles %v", branch, len(placed), roles)
	}
	return onOrder, nil
}
