package skills_test

import (
	"os"
	"path/filepath"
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
		"| 1 | gatherer | `gather` | claude-opus-5-5 | medium |",
		"| 2 | reviewer | `review-design` |",
		"| 3 | teacher ⇄ student | `tutor`, `learn` | claude-opus-5-5, claude-haiku-5-5 | medium, low |",
		"| 4 | auditor ‖ reviewer | `audit`, `review-code` |",
		"| 5 | pilot ‖ tester ‖ profiler | `pilot`, `test`, `profile` |",
		"| 6 | scribe | `scribe` |", "| 7 | chronicler | `chronicle` |",
		"at most 3 work units",
		"Polaris refuses a 7th live agent", "`polaris sim`",
		"**\"It would be a larger change\" is a stop sign",
		"`rework round N`", "`re-prove after rebase`",
		"Start one teacher per work unit", "the teacher starts its own student", "A pair counts as 2 of your 6 agents",
		"`polaris agent merge <student>`", "`polaris agent discard <id>`",
		"**If `plan.md` or `log.md` already exist, carry on from them**", "`polaris agent status`",
		"run step 6, then step 7", "`polaris order ready`",
		"a guard against mistakes between cooperating agents, not security",
		"`corrections.md`",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("drive/SKILL.md no longer contains %q", needle)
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
		onOrder := orderBranchRoles(cells[2], cells[6])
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

// orderBranchRoles is the roles a row puts on the order branch. The
// branch cell is "order" for all of them, or segments such as "pilot,
// tester on `sub`; profiler on order".
func orderBranchRoles(rolesCell, branchCell string) []string {
	roles := strings.FieldsFunc(rolesCell, func(r rune) bool { return r == '‖' || r == ' ' })
	branch := strings.TrimSpace(branchCell)
	if branch == "order" {
		return roles
	}
	var onOrder []string
	for _, segment := range strings.Split(branch, ";") {
		names, where, ok := strings.Cut(strings.TrimSpace(segment), " on ")
		if !ok || strings.Trim(where, "` ") != "order" {
			continue
		}
		for _, name := range strings.Split(names, ",") {
			onOrder = append(onOrder, strings.TrimSpace(name))
		}
	}
	return onOrder
}
