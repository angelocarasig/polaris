package skills_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestScribeAndChronicleContracts pins the scribe and the chronicler. The
// scribe fixes only the docs the change made wrong, where they live, and
// creates no doc file the ticket did not ask for. The chronicler climbs the
// ladder (architecture, type, a lint rule naming the root cause and the
// fix, a test, prose last), proves each check fails on this ticket's real
// example, blocks new occurrences first, and files existing ones as one
// backlog cleanup issue. Neither writes a project brain.
func TestScribeAndChronicleContracts(t *testing.T) {
	want := map[string][]string{
		"scribe/SKILL.md": {
			"made wrong or incomplete", "where they already live",
			"**Never create a doc file the ticket did not ask for.**",
			"--kind docs", "--meta-json", "## No docs impact",
			"**Write it as short plain dot points**", "never one dense sentence", "never a list of paths run together",
			"- No docs mention the changed code.", "- README.md covers user features only, so it is still right.",
			"one bullet per file (`path`: what changed and why)",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
			`polaris order timeline --order "$POLARIS_ORDER_ID"`, "log.md", "End it with `## Polaris`", "Evidence:", "Fix:",
		},
		"chronicle/SKILL.md": {
			"## 0. Reflect on the run", "**Start from Polaris's own record, not the agents' accounts of themselves:**",
			`polaris order timeline --order "$POLARIS_ORDER_ID" > "$T"`, `"$(dirname "$POLARIS_BRIEF")/../../log.md"`,
			"every agent's `report.md`, `instructions.md` and brief", "the scribe's report",
			"It opens with `## Polaris`", "Evidence: <the timeline or log line, the session, the time>. Fix: <the change to Polaris",
			"`### Cost` is never `None.`", `"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$R" "$TJ"`,
			`polaris order timeline --order "$POLARIS_ORDER_ID" --json > "$TJ"`,
			"**Every finding must appear in your report by its ID**", "`### Dismissed`",
			"**`### Role breaches` is `None.` only when the timeline lists no `breach-` finding and you checked the agent folders yourself**",
			"`corrections.md`",
			"1. **Architecture or an API change**", "2. **A type**",
			"3. **A lint rule whose error names the root cause and the fix**", "4. **A test**",
			"5. **Prose, last**",
			"`[enforce] ratchet`", "SwiftLint", "`swift-format`", "eslint",
			"**Prove each new check fails on a real example from this ticket**",
			`AT="$(polaris skills path test)/scripts/at-commit.sh"`,
			`"$AT" --commit <commit with the mistake> --copy <the rule's config file> -- <the check, word by word>`,
			"**Block new occurrences first**",
			"polaris issue create", "--backlog", "--label polaris", "--wait",
			"one cleanup issue", "never edit product code",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
		},
		"NOTICE.md": {"`chronicle`: `correct`"},
	}
	for path, needles := range want {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s no longer contains %q", path, needle)
			}
		}
	}
	for _, path := range []string{"scribe/SKILL.md", "chronicle/SKILL.md", "drive/SKILL.md"} {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), ".polaris/brain") {
			t.Errorf("%s still sends agents to a project brain", path)
		}
	}
}

// chronicleAreas are the areas of the chronicler's reflection, as its
// check-report.sh requires them.
var chronicleAreas = []string{"Idle and waiting", "Failures and restarts", "Wasted work", "Role breaches", "Verification", "Cost", "Scope"}

// TestChronicleReflectsOnEveryArea keeps the chronicler's list of what to
// look for and its report check in step, and runs the check: a reflection
// from the timeline covers every area, each finding with its evidence and
// the Polaris fix, and gives the cost by role.
func TestChronicleReflectsOnEveryArea(t *testing.T) {
	data, err := os.ReadFile("chronicle/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, line := range strings.Split(string(data), "\n") {
		if name, ok := strings.CutPrefix(line, "- **"); ok {
			if name, _, ok := strings.Cut(name, ":**"); ok {
				listed = append(listed, name)
			}
		}
	}
	if !slices.Equal(listed, chronicleAreas) {
		t.Fatalf("chronicle/SKILL.md lists areas %q, want %q, as check-report.sh requires", listed, chronicleAreas)
	}

	// Findings from a run like ALE-1, one area at a time.
	areas := map[string]string{
		"Idle and waiting": "- **Driver idle 8 minutes after a report**: gatherer-2 reported at 22:59:27, the driver acted at 23:07.\n" +
			"  Evidence: timeline gap 22:59-23:07, watch interval 480000. Fix: wake agent watch on state writes.\n",
		"Failures and restarts": "- **Gatherer ended without a report**: its subagents were killed. Evidence: sessions gatherer-1 a0-a3. " +
			"Fix: run subagents in the foreground.\n",
		"Wasted work":   "- **A cosmetic round**: teacher-3 round 3 only retouched MARK labels. Evidence: log 12:54:47Z. Fix: tutor bans cosmetic rounds.\n",
		"Role breaches": "- **Teacher drafted the code**: teacher-2 wrote drafts/ and its own worktree. Evidence: session teacher-2 12:51Z. Fix: deny source writes for teachers.\n",
		"Verification":  "- **Totals not comparable**: 1982, 1470, 2021. Evidence: log 13:00:31Z. Fix: one verify.sh per order.\n",
		"Cost":          "| Role | Model | Cost |\n|---|---|---|\n| gatherer | opus | $5.71 |\n",
		"Scope":         "None.\n",
	}
	report := func(skip, replace, with string) string {
		var b strings.Builder
		b.WriteString("# Chronicle\n\n## Polaris\n\n")
		for _, area := range chronicleAreas {
			if area == skip {
				continue
			}
			b.WriteString("### " + area + "\n" + areas[area] + "\n")
		}
		b.WriteString("## Classes\nNo corrections.\n")
		return strings.Replace(b.String(), replace, with, 1)
	}
	// The timeline's findings: the report above names breach-1 and
	// verify-1 and dismisses wait-10.
	timeline := `{"order_id":"ALE-1","agents":[{"id":"reviewer-1"}],"findings":[{"id": "breach-1","section":"breaches"},{"id":"verify-1"},{"id":"wait-10"}]}`
	named := "### Dismissed\n- wait-10: the queue was the user's restart, not the run's\n"
	areas["Role breaches"] = strings.Replace(areas["Role breaches"], "Teacher drafted the code**", "Teacher drafted the code** (breach-1)", 1)
	areas["Verification"] = strings.Replace(areas["Verification"], "Totals not comparable**", "Totals not comparable** (verify-1)", 1)
	full := func(skip, replace, with string) string {
		return strings.Replace(report(skip, replace, with), "## Classes", named+"\n## Classes", 1)
	}
	for _, tt := range []struct{ name, report, timeline, wantErr string }{
		{"complete", full("", "", ""), timeline, ""},
		{"no timeline findings", report("", "", ""), `{"findings":[]}`, ""},
		{"a finding not named", report("", "", ""), timeline, "timeline findings not in the report: wait-10"},
		{"wait-1 is not wait-10", strings.Replace(full("", "", ""), "wait-10", "wait-1", 1), timeline, "not in the report: wait-10"},
		{"breaches said None", full("", areas["Role breaches"], "None.\n- breach-1 dismissed\n"), timeline, `"### Role breaches" says None. but the timeline lists 1 breach`},
		{"breaches None with none listed", report("", areas["Role breaches"], "None.\n"), `{"findings":[{"id":"verify-1"}]}`, ""},
		{"no timeline", report("", "", ""), "", "timeline"},
		{"no reflection", "# Chronicle\n\n## Classes\nNone.\n", timeline, `no "## Polaris" section`},
		{"an area left out", full("Role breaches", "", ""), timeline, `has no "### Role breaches"`},
		{"an empty area", full("", "None.\n", ""), timeline, `"### Scope" is empty`},
		{"no evidence", full("", "Evidence: log 13:00:31Z. ", ""), timeline, "a finding needs Evidence:"},
		{"no fix", full("", "Fix: run subagents in the foreground.", ""), timeline, "a finding needs Evidence:"},
		{"no cost", full("", areas["Cost"], "None.\n"), timeline, `"### Cost" says None.`},
		{"prose", full("", "None.\n", "Nothing to say.\n"), timeline, "not a finding"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "report.md")
			if err := os.WriteFile(path, []byte(tt.report), 0o644); err != nil {
				t.Fatal(err)
			}
			tl := filepath.Join(dir, "timeline.json")
			if tt.timeline != "" {
				if err := os.WriteFile(tl, []byte(tt.timeline), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", filepath.Join("chronicle", "scripts", "check-report.sh"), path, tl)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("check-report.sh: %v\n%s", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("check-report.sh = %v, %q; want a failure saying %q", err, stderr.String(), tt.wantErr)
			}
		})
	}
}
