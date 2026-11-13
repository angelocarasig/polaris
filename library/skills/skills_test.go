// Package skills_test checks the shared skills library that polaris skills
// install links into ~/.polaris/skills. Script golden tests for library
// skills live here too.
package skills_test

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/commitmsg"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/skill"
)

// TestLibrarySkillsParse checks that every library skill has valid
// frontmatter whose name matches its folder, so it resolves under that name
// once linked.
func TestLibrarySkillsParse(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read library: %v", err)
	}
	found := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		found++
		name := entry.Name()
		meta, err := skill.Resolver{SearchPaths: []string{"."}}.ResolveWithMeta(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if meta.Frontmatter.Name != name {
			t.Errorf("%s: frontmatter name = %q, want the folder name", name, meta.Frontmatter.Name)
		}
		if meta.Frontmatter.Description == "" {
			t.Errorf("%s: missing description", name)
		}
	}
	if found == 0 {
		t.Fatal("library has no skills")
	}
}

// TestLibraryStageKinds pins each skill's stage_kind and whether the
// scheduler sees it. drive is the one stage of every delivery order, which
// Polaris adds itself; role skills are no stages at all.
func TestLibraryStageKinds(t *testing.T) {
	want := map[string]struct {
		kind        string
		schedulable bool
	}{
		"schedule": {"", true},
		"drive":    {"drive", false},
		"land":     {"land", false},
		"resolve":  {"resolve", false},
		"pilot":    {"", false},
		"test":     {"", false},
		"profile":  {"", false},
		// scribe and chronicle are the last two roles of the drive pipeline.
		"scribe":    {"", false},
		"chronicle": {"", false},
		"gather":    {"", false},
		"tutor":     {"", false},
		"learn":     {"", false},
		"audit":     {"", false},
		// review-code is the reviewer's code pass, a role skill too.
		"review-code": {"", false},
		// review-design is a role skill too, run by the reviewer agent.
		"review-design": {"", false},
	}
	for name, w := range want {
		data, err := os.ReadFile(filepath.Join(name, "SKILL.md"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		fm, _, err := skill.ParseFrontmatter(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if fm.StageKind != w.kind || fm.IsTaskType() != w.schedulable {
			t.Errorf("%s: stage_kind %q, schedulable %v; want %q, %v", name, fm.StageKind, fm.IsTaskType(), w.kind, w.schedulable)
		}
	}
	// docs became the scribe role, and reflect went with the project brain.
	for _, gone := range []string{"execute", "plan", "quality", "revise", "verify-ios", "test-proof", "docs", "reflect"} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s: the old pipeline's stage skill is still here", gone)
		}
	}
}

// TestDocsAndDriveRegistration checks that docs is a schedulable proof stage
// and that drive is registered for Polaris but hidden from the scheduler,
// which never builds an order's stages itself.
func TestDocsAndDriveRegistration(t *testing.T) {
	r := skill.Resolver{SearchPaths: []string{"."}}
	names := func(metas []skill.SkillMeta) map[string]skill.Frontmatter {
		out := make(map[string]skill.Frontmatter, len(metas))
		for _, m := range metas {
			out[m.Name] = m.Frontmatter
		}
		return out
	}
	taskTypes, err := r.DiscoverTaskTypes()
	if err != nil {
		t.Fatalf("discover task types: %v", err)
	}
	registered, err := r.DiscoverRegistered()
	if err != nil {
		t.Fatalf("discover registered: %v", err)
	}
	schedulable, stages := names(taskTypes), names(registered)

	// The drive stage is the only schedulable delivery work; scribe runs as
	// a role agent inside it.
	if _, ok := schedulable["scribe"]; ok {
		t.Error("scribe: schedulable; it is a role skill the driver spawns")
	}
	if _, ok := schedulable["drive"]; ok {
		t.Error("drive: schedulable; only Polaris may add it")
	}
	if fm, ok := stages["drive"]; !ok {
		t.Error("drive: not registered")
	} else if fm.StageKind != "drive" {
		t.Errorf("drive: stage_kind = %q, want drive", fm.StageKind)
	}
}

// TestGatherAndReviewDesignContracts pins what the gatherer and the design
// reviewer must hand back and how: read-only, every section of their
// report, the rules that keep legacy code and quick fixes out, and the
// check that runs before they report.
func TestGatherAndReviewDesignContracts(t *testing.T) {
	want := map[string][]string{
		"gather/SKILL.md": {
			"**you never edit product code or commit.**",
			`G="$(dirname "$POLARIS_BRIEF")/gather.md"`,
			"| `## Affected code` |", "| `## Examples to copy` |", "| `## Docs and tests` |", "| `## History` |",
			"| `## Outside research` |", "| `## Screens` |", "| `## Open questions` |",
			`"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$G"`, `polaris agent report --summary "$G"`,
			"Cite a real `file:line` for every claim", "Never invent a caller or an API",
			"Never point at legacy code", "`Inference:`", "`Unverified:`",
			"`polaris proof config --json`", "`feature_map`", "`polaris proof map path <screen>`",
			"`polaris sim acquire --wait`", "Never create, boot or clone a simulator yourself",
			"`polaris job run --name <n> -- <cmd>`", "never `nohup` or `sleep`", "`$POLARIS_SCRATCH`, never `/tmp`",
		},
		"review-design/SKILL.md": {
			"**you never edit product code or commit.**",
			`D="$(dirname "$POLARIS_BRIEF")/design-review.md"`,
			"| `## Feasibility` |", "| `## Approach` |", "| `## Gotchas` |", "| `## State chart` |",
			"| `## Panel` |", "| `## Tests and proof` |",
			`"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$D"`, `polaris agent report --summary "$D"`,
			"**you ran real code that would fail if you were wrong**",
			"sketch two different shapes", "**When the right fix needs an API change, say so.**",
			"Never recommend a quick fix", "`stateDiagram-v2`", "never a variable name",
			"keep `;`, `\"`, `<` and `>` out of state names and labels", "`Not UI-facing: <why>`", "**Required for every UI-facing change**", "`Not UI-facing: copy only`",
			"In one message, start three subagents with the Agent tool",
			"| Reviewer | Pick | Why | Tweak |", "`Driver decides:`",
			"`pilot` for anything a user sees", "`test` always", "`profile` only where speed or memory is at stake",
		},
		"review-design/references/panel-ux-designer.md":  {"**Pick:**", "**Why:**", "**Tweak:**", "**Risk:**"},
		"review-design/references/panel-average-user.md": {"**Pick:**", "**Why:**", "**Tweak:**", "**Confusing:**"},
		"review-design/references/panel-power-user.md":   {"**Pick:**", "**Why:**", "**Tweak:**", "**Edge case:**"},
		"NOTICE.md": {"`gather`: `blast-radius`, `how` and `why`", "`review-design`: `architect`, `interrogate`, `statechart`", "## cardea", "Copyright (c) 2026 yuzuholic"},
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
}

// TestTutorAndLearnContracts pins the teacher and student pair: the teacher
// writes exact instructions, starts its Haiku student on a sub-branch,
// watches only it, checks each round itself, sends corrections that reopen
// it, rejects quick fixes and comments, escalates after 5 rounds and
// reports the branch to merge with evidence; the student does exactly what
// it is told, adds no markdown or comments, runs the named checks and
// reports their output.
func TestTutorAndLearnContracts(t *testing.T) {
	want := map[string][]string{
		"tutor/SKILL.md": {
			"**You never edit product code yourself.**",
			"**A criterion that is a performance number**", "`polaris sim acquire --wait --exclusive`",
			"Never judge a number measured on an ordinary lease", "`polaris job run --name measure -- <command>`",
			`I="$(dirname "$POLARIS_BRIEF")/instructions.md"`, `"$(dirname "$POLARIS_BRIEF")/../../plan.md"`,
			"`gather.md`", "`design-review.md`",
			"polaris agent spawn --id \"$S\" --role student --skill learn --model claude-haiku-5-5 --effort low --branch sub",
			`--brief "$I"`, "--criterion",
			"counts against the driver's 6",
			`polaris agent watch --agent "$S"`, "as one Bash call with `timeout: 600000`",
			"Run every check yourself", `git diff "$ORDER_BRANCH...$STUDENT_BRANCH"`,
			"Reject quick fixes", "justification comment",
			`polaris agent steer "$S"`, "reopens your student on its branch",
			"**At most 5 rounds.**", "--blocked",
			`polaris agent merge $S`, "the exact command and its output",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, "**no_live_agents:**",
			"**Reopened by the driver:**",
			"**You never write or draft source code, anywhere.**", "no `drafts/`, `files/` or scratch copies, no apply scripts",
			"no method bodies, no file contents", "refuses `git worktree`", "no UDID, lease or simulator name in the instructions",
			"the behaviour it has afterwards", "by path and line",
			`"$POLARIS_SKILL_DIR/scripts/check-instructions.sh" "$I"`,
			"**Start your student within 10 minutes of starting.**", "Never change the instructions under a running student.",
			"with no other flags: Polaris saves your place",
			"**Review the student's code, every hunk**",
			`V="$(dirname "$POLARIS_BRIEF")/../../verify.sh"`, `polaris job run --name verify-<round> -- "$V"`, "`polaris sim release`",
			"**Only real defects:**", "**Never spend a round on cosmetics:**",
			"Polaris tells the student so", "`$POLARIS_SCRATCH`",
		},
		"learn/SKILL.md": {
			"**Do exactly what your instructions say, in their order, and nothing more.**",
			"Never create a markdown file", "Write no comments", "Swift file header",
			"`type: subject`", "Run every check the instructions name",
			"the exact command and its output", "polaris agent report --summary",
			"\"It would be a larger change\"", "--blocked",
			"apply exactly those corrections",
			"**A merge conflict:**", "merge the order branch into yours",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, "never inside your worktree, and never commit it",
			"**Before you report, commit every change:** `git status --porcelain` must print nothing",
			"Polaris refuses a report while your worktree has uncommitted changes",
			"Never copy a file in from anywhere else", "never in `/tmp`",
			"never on a UDID from your instructions or anyone else's", "`polaris sim acquire --wait` as one Bash call",
			"Exit 3 means still queued: run the same command again", "`polaris sim mine --json`", "`polaris sim release`",
			"polaris job run --name <name> -- <command>", "polaris job wait <name>", "Never `sleep`",
			`V="$(dirname "$POLARIS_BRIEF")/../../verify.sh"`, `polaris job run --name verify -- "$V"`, "`verify.sh`'s total line",
			"your earlier work is merged into the order branch",
		},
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
	// The teacher's watch takes no backoff or token flags: min = max
	// pinned one teacher's waits to 9 minutes.
	if data, err := os.ReadFile("tutor/SKILL.md"); err == nil {
		for _, gone := range []string{"--min", "--max", "--since"} {
			if strings.Contains(string(data), gone) {
				t.Errorf("tutor/SKILL.md mentions %q", gone)
			}
		}
	}
}

// TestAuditAndReviewCodeContracts pins the auditor and the code reviewer:
// read-only, the audit's mechanical checks run by its scripts before any
// judgment, the Swift header exception, new markdown as a finding, the
// ux-writing rules, and the code review's sections and markers.
func TestAuditAndReviewCodeContracts(t *testing.T) {
	want := map[string][]string{
		"audit/SKILL.md": {
			"**You fix nothing**", "Mechanical checks first, judgment last",
			`"$POLARIS_SKILL_DIR/scripts/run.sh" "$BASE" > "$A"`, `A="$(dirname "$POLARIS_BRIEF")/audit.md"`,
			"`comments.sh`", "the Swift file header, the `//` block a `.swift` file opens with",
			"`markdown.sh`", "`hygiene.sh`", "`polaris enforce commits`", "`polaris enforce ratchet`", "`[enforce]` commands",
			"zero warnings", "xcodebuild", "## Judgment", "references/ux-writing.md", "Magic numbers", "## Verdict",
			`polaris agent report --summary "$A"`,
			"**Long violation listings stay in `$A`**", "keep it to the findings summary",
		},
		"audit/references/ux-writing.md": {"## The substitution test", "## Patterns to rewrite", "## Voice"},
		"review-code/SKILL.md": {
			"**You fix nothing**", `R="$(dirname "$POLARIS_BRIEF")/code-review.md"`,
			"| `## Maintainability` |", "| `## SOLID` |", "| `## Platform APIs` |", "| `## Copied anti-patterns` |", "| `## API design` |",
			"Observation (`@Observable`) over Combine or `ObservableObject`", "SwiftUI over UIKit", "async/await over completion handlers", "React 19",
			"a lint rule to stop new copies", "the API is the problem",
			"`- **blocking** path:line:", "`- **non-blocking** …`",
			`"$POLARIS_SKILL_DIR/scripts/check-report.sh" "$R" "$BASE"`, `polaris agent report --summary "$R"`,
			"**A file you did not read is a file you did not review.**", "`git diff --numstat \"$BASE\"...HEAD`",
			"Never sample, and never take a unit's report for its code",
			"**A large diff is split across subagents.**", "Over about 1500 changed lines", "all in one message so they run side by side",
			"`## Coverage`", "`| File | Read by |`", "each changed file the coverage table leaves out",
		},
		"NOTICE.md": {"`audit`: `no-comments`", "`audit`: `comment-audit` and `ux-writing`"},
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
}

// TestAIAttributionContract pins the ai-attribution skill: a domain skill
// (never scheduled, no stage) carrying the one-line format, the full AI
// mention list and the rewrite procedure, and checks every library skill's
// example commit follows the format.
func TestAIAttributionContract(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("ai-attribution", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	fm, body, err := skill.ParseFrontmatter(data)
	if err != nil {
		t.Fatal(err)
	}
	if fm.IsTaskType() || fm.StageKind != "" {
		t.Errorf("ai-attribution: schedule %v, stage_kind %q; want a domain skill", fm.IsTaskType(), fm.StageKind)
	}
	text := string(body)
	for _, needle := range []string{
		"<type>: <subject>",
		"`feat fix docs style refactor test chore perf ci build`",
		"No scope",
		"at most **71 characters**",
		"**No body.**",
		"`Co-Authored-By:`", "`Signed-off-by:`", "`Generated-By:`",
		"`🤖 Generated with Claude Code`",
		"`(closes #N)`",
		"`claude`, `anthropic`, `chatgpt`, `openai`, `copilot`, `cursor`, `gemini`, `codex`, `🤖`, `claude.ai/code/session_`, `noreply@anthropic.com`",
		"`commit.ai_mention`",
		"`chore: <stage> stage for <order>`",
		"one-line subject and an empty body", "`merge.sh`",
		"git diff \"$OLD\" HEAD",
		"--force-with-lease=<branch>:\"$OLD\"",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("ai-attribution no longer contains %q", needle)
		}
	}

	commit := regexp.MustCompile(`git commit ([^\n` + "`" + `]*)`)
	message := regexp.MustCompile(`^-m "(feat|fix|docs|style|refactor|test|chore|perf|ci|build): [a-z<][^"]*[^".]"$`)
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(entry.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		for _, m := range commit.FindAllStringSubmatch(string(data), -1) {
			if args := strings.TrimSpace(m[1]); !message.MatchString(args) {
				t.Errorf("%s: example %q is not one -m with a one-line \"<type>: <subject>\"", entry.Name(), m[0])
			}
		}
	}
}

// TestGHRepoContract keeps the skills that call gh on the delivery
// repository.
func TestGHRepoContract(t *testing.T) {
	// The repository comes from GH_REPO, never from gh's guess at the
	// checkout's remotes, which can be an upstream project (gate 54).
	for _, name := range []string{"drive/SKILL.md", "land/scripts/threads.sh"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "'{owner}'") || strings.Contains(string(data), "{owner}/{repo}") {
			t.Errorf("%s leaves the repository to gh's {owner}/{repo} guess; use $GH_REPO", name)
		}
	}
}

// runSplitFlow runs verify-ios's flow splitter on flow and returns its
// stdout, stderr and the directory it wrote chunks to.
func runSplitFlow(t *testing.T, flow string) (stdout, stderr, out string, err error) {
	t.Helper()
	if _, lookErr := exec.LookPath("bash"); lookErr != nil {
		t.Skip("bash not installed")
	}
	script, absErr := filepath.Abs(filepath.Join("pilot", "scripts", "split-flow.sh"))
	if absErr != nil {
		t.Fatal(absErr)
	}
	dir := t.TempDir()
	flowPath := filepath.Join(dir, "feature.txt")
	if writeErr := os.WriteFile(flowPath, []byte(flow), 0o644); writeErr != nil {
		t.Fatal(writeErr)
	}
	out = filepath.Join(dir, "chunks")
	cmd := exec.Command("bash", script, flowPath, out)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	return so.String(), se.String(), out, err
}

// TestVerifyIOSSplitFlow is the flow splitter's golden test: each
// `# screenshot:` marker ends a chunk, step-less chunks are reported as -,
// and steps after the last marker form a final chunk with no screenshot.
func TestVerifyIOSSplitFlow(t *testing.T) {
	flow := "# Settings demo\r\n" +
		"# screenshot: launch\n" +
		"tap --id General --wait-timeout 5\n" +
		"sleep 1\n" +
		"\n" +
		"  # screenshot:   general  \n" +
		"gesture scroll-down\n" +
		"type 'wallpaper'\n" +
		"sleep 0.5\n" +
		"#screenshot: search.results\n" +
		"# a plain comment\n" +
		"# screenshot: same_screen\n" +
		"button home"
	stdout, stderr, out, err := runSplitFlow(t, flow)
	if err != nil {
		t.Fatalf("split-flow: %v\n%s", err, stderr)
	}

	wantPlan := strings.Join([]string{
		"-\tlaunch",
		filepath.Join(out, "02.txt") + "\tgeneral",
		filepath.Join(out, "03.txt") + "\tsearch.results",
		"-\tsame_screen",
		filepath.Join(out, "05.txt") + "\t",
	}, "\n") + "\n"
	if stdout != wantPlan {
		t.Fatalf("plan:\n%q\nwant:\n%q", stdout, wantPlan)
	}

	wantChunks := map[string]string{
		"02.txt": "tap --id General --wait-timeout 5\nsleep 1\n\n",
		"03.txt": "gesture scroll-down\ntype 'wallpaper'\nsleep 0.5\n",
		"05.txt": "button home\n",
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(wantChunks) {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("chunk files = %v, want %d files", names, len(wantChunks))
	}
	for name, want := range wantChunks {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestVerifyIOSSplitFlowRejects(t *testing.T) {
	tests := []struct {
		name, flow, wantErr string
	}{
		{"udid in a step", "tap --id A --udid X\n# screenshot: a\n", "must not contain --udid"},
		{"duplicate name", "# screenshot: a\ntap --id A\n# screenshot: a\n", "duplicate screenshot name"},
		{"unsafe name", "# screenshot: ../evil\n", "must use only"},
		{"no markers", "tap --id A\n", "has no '# screenshot: <name>' markers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, stderr, _, err := runSplitFlow(t, tt.flow)
			if err == nil {
				t.Fatalf("split-flow succeeded, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(stderr, tt.wantErr) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr, tt.wantErr)
			}
		})
	}
}

var updateGolden = flag.Bool("update", false, "rewrite the test-proof golden files")

// fakePolaris is a polaris stand-in for the skill scripts: `proof config
// --json` prints a config rooted at state, and every other call is appended
// to calls, one line of arguments each.
type fakePolaris struct {
	bin, state, calls string
	ios               bool
	// signing is [proof.ios] signing when ios is set.
	signing string
}

// newFakePolaris returns a fake whose config has the default [github]
// remote and base, origin and main, and the default adhoc signing.
func newFakePolaris(t *testing.T, ios bool) fakePolaris {
	t.Helper()
	dir := t.TempDir()
	f := fakePolaris{
		bin:     filepath.Join(dir, "polaris"),
		state:   filepath.Join(dir, "state"),
		calls:   filepath.Join(dir, "calls.txt"),
		ios:     ios,
		signing: "adhoc",
	}
	f.setGitHub(t, "origin", "main")
	return f
}

// setGitHub rewrites the fake so `proof config --json` reports remote and
// base as the [github] remote and base.
func (f fakePolaris) setGitHub(t *testing.T, remote, base string) {
	t.Helper()
	iosJSON := "null"
	if f.ios {
		iosJSON = `{"workspace":"","project":"App.xcodeproj","scheme":"App","bundle_id":"","golden_simulator":"iPhone","signing":"` +
			f.signing + `"}`
	}
	config := `{"ios":` + iosJSON + `,"flows_dir":"` + f.state + `/../flows","state_dir":"` + f.state +
		`","proof_dir":null,"baseline_dir":"` + f.state + `/proof-baseline","remote":"` + remote +
		`","base":"` + base + `"}`
	script := "#!/bin/sh\n" +
		"if [ \"$1 $2 $3\" = \"proof config --json\" ]; then\n" +
		"  echo '" + config + "'\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo \"$*\" >>'" + f.calls + "'\n" +
		"if [ \"$1 $2\" = \"sim acquire\" ] && [ -n \"${FAKE_SIM_QUEUED:-}\" ]; then\n" +
		"  echo '{\"status\":\"queued\",\"lease_id\":\"sim-5\"}'\n" +
		"  exit 3\n" +
		"fi\n" +
		"if [ \"$1 $2\" = \"sim acquire\" ]; then\n" +
		"  echo '{\"status\":\"held\",\"lease_id\":\"sim-5\",\"udid\":\"LEASED-UDID\",\"name\":\"polaris-ord-1-verify-ios\"}'\n" +
		"fi\n"
	if err := os.WriteFile(f.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// runTestProof runs a test-proof script as order ord-1 in worktree.
func runTestProof(t *testing.T, f fakePolaris, worktree, script string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, lookErr := exec.LookPath(tool); lookErr != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	path, absErr := filepath.Abs(filepath.Join("test", "scripts", script))
	if absErr != nil {
		t.Fatal(absErr)
	}
	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"POLARIS_BIN="+f.bin,
		"POLARIS_ORDER_ID=ord-1",
		"POLARIS_AGENT_ID=tester-1",
		"POLARIS_WORKTREE="+worktree,
	)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	return so.String(), se.String(), err
}

// TestTestProofGolden runs each test-proof runner with --from-json on the
// recorded tool outputs in test-proof/testdata/<case>/input and compares
// tests.json and tests.md with the golden files next to it. A case with a
// baseline.json gets it as <baseline_dir>/<base>.json, so its coverage delta
// is computed. Run with -update to rewrite the golden files.
//
// The gotest input was recorded from a scratch Go module; the xcresult
// summary and tests JSON from a scratch Swift package under xcodebuild test,
// with paths rewritten to /work/Calc and an app target added to the
// coverage report; xcresult-build-failure from the same package with a
// compile error; the JUnit XML is hand-written.
func TestTestProofGolden(t *testing.T) {
	cases := []struct {
		name, script, worktree, base string
		needs                        []string
	}{
		{name: "gotest", script: "gotest.sh", worktree: "/work/calc"},
		{name: "xcresult", script: "xcresult.sh", worktree: "/work/Calc", base: "aaaa111"},
		{name: "xcresult-build-failure", script: "xcresult.sh", worktree: "/work/Calc"},
		{name: "junit", script: "junit.sh", worktree: "/work/shop", base: "bbbb222", needs: []string{"xmllint"}},
		{name: "none", script: "none.sh", worktree: "/work/empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, tool := range tc.needs {
				if _, err := exec.LookPath(tool); err != nil {
					t.Skipf("%s not installed", tool)
				}
			}
			dir := filepath.Join("test", "testdata", tc.name)
			f := newFakePolaris(t, false)
			if tc.base != "" {
				baseline, err := os.ReadFile(filepath.Join(dir, "baseline.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(f.state, "proof-baseline"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.state, "proof-baseline", tc.base+".json"), baseline, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var args []string
			if tc.script != "none.sh" {
				input, err := filepath.Abs(filepath.Join(dir, "input"))
				if err != nil {
					t.Fatal(err)
				}
				args = append(args, "--from-json", input)
			}
			if tc.base != "" {
				args = append(args, "--base", tc.base)
			}
			stdout, stderr, err := runTestProof(t, f, tc.worktree, tc.script, args...)
			if err != nil {
				t.Fatalf("%s: %v\n%s", tc.script, err, stderr)
			}
			work := filepath.Join(f.state, "test-proof", "ord-1")
			if strings.TrimSpace(stdout) != work {
				t.Errorf("stdout = %q, want the work dir %q", stdout, work)
			}
			for _, name := range []string{"tests.json", "tests.md"} {
				got, err := os.ReadFile(filepath.Join(work, name))
				if err != nil {
					t.Fatal(err)
				}
				golden := filepath.Join(dir, "want."+strings.TrimPrefix(filepath.Ext(name), "."))
				if *updateGolden {
					if err := os.WriteFile(golden, got, 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatalf("%v (run with -update to create it)", err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s differs from %s:\n%s", name, golden, got)
				}
			}
		})
	}
}

// TestTestProofRegister checks register.sh passes the results to polaris
// proof add as a tests item with a summary title and the Meta file.
func TestTestProofRegister(t *testing.T) {
	f := newFakePolaris(t, false)
	input, err := filepath.Abs(filepath.Join("test", "testdata", "gotest", "input"))
	if err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runTestProof(t, f, "/work/calc", "gotest.sh", "--from-json", input); err != nil {
		t.Fatalf("gotest.sh: %v\n%s", err, stderr)
	}
	if _, stderr, err := runTestProof(t, f, "/work/calc", "register.sh"); err != nil {
		t.Fatalf("register.sh: %v\n%s", err, stderr)
	}
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(f.state, "test-proof", "ord-1")
	want := "proof add " + filepath.Join(work, "tests.md") + " --kind tests" +
		" --title Tests: 3 passed, 3 failed, 1 skipped --meta-json " + filepath.Join(work, "tests.json") + "\n"
	if string(calls) != want {
		t.Fatalf("polaris calls:\n%q\nwant:\n%q", calls, want)
	}
}

// TestTestProofDetect pins the runner order: an Xcode project only counts
// with [proof.ios], then go.mod, then a JUnit-capable package.json.
func TestTestProofDetect(t *testing.T) {
	tests := []struct {
		name  string
		ios   bool
		files map[string]string
		want  string
	}{
		{"xcode with proof.ios", true, map[string]string{"App.xcodeproj/project.pbxproj": "", "go.mod": "module x\n"}, "xcresult"},
		{"xcode without proof.ios", false, map[string]string{"App.xcodeproj/project.pbxproj": "", "go.mod": "module x\n"}, "gotest"},
		{"go before js", false, map[string]string{"go.mod": "module x\n", "package.json": `{"devDependencies":{"vitest":"^3"}}`}, "gotest"},
		{"vitest", false, map[string]string{"package.json": `{"devDependencies":{"vitest":"^3"}}`}, "junit"},
		{"jest-junit", false, map[string]string{"package.json": `{"dependencies":{"jest":"^30"},"devDependencies":{"jest-junit":"^16"}}`}, "junit"},
		{"plain jest", false, map[string]string{"package.json": `{"devDependencies":{"jest":"^30"}}`}, "none"},
		{"empty", true, nil, "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worktree := t.TempDir()
			for name, content := range tt.files {
				path := filepath.Join(worktree, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			stdout, stderr, err := runTestProof(t, newFakePolaris(t, tt.ios), worktree, "detect.sh")
			if err != nil {
				t.Fatalf("detect.sh: %v\n%s", err, stderr)
			}
			if got := strings.TrimSpace(stdout); got != tt.want {
				t.Fatalf("detect.sh = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestIOSSigningArgs runs verify-ios's build.sh and test-proof's xcresult.sh
// against fake xcodebuild, xcrun and axe, and checks the signing settings
// each passes to xcodebuild build and test. Ad hoc signing is the default:
// an unsigned build has no entitlements, so an app that needs an App Group
// crashes on launch and takes the XCTest host down with it.
func TestIOSSigningArgs(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	adhoc := []string{"CODE_SIGN_IDENTITY=-", "CODE_SIGN_STYLE=Manual", "DEVELOPMENT_TEAM=", "PROVISIONING_PROFILE_SPECIFIER="}
	unsigned := []string{"CODE_SIGNING_ALLOWED=NO"}
	tests := []struct {
		signing       string
		want, notWant []string
	}{
		{"adhoc", adhoc, unsigned},
		{"none", unsigned, adhoc},
	}
	for _, tt := range tests {
		for _, script := range []string{"pilot/scripts/build.sh", "test/scripts/xcresult.sh"} {
			t.Run(tt.signing+"/"+filepath.Base(script), func(t *testing.T) {
				f := newFakePolaris(t, true)
				f.signing = tt.signing
				f.setGitHub(t, "origin", "main")
				argsFile := fakeXcode(t)
				udidDir := filepath.Join(f.state, "pilot", "ord-1", "pilot-1")
				if err := os.MkdirAll(udidDir, 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(udidDir, "udid"), "SIM-UDID\n")
				app := filepath.Join(f.state, "derived", "ord-1", "pilot-1", "Build", "Products", "Debug-iphonesimulator", "App.app")
				if err := os.MkdirAll(app, 0o755); err != nil {
					t.Fatal(err)
				}

				path, err := filepath.Abs(filepath.FromSlash(script))
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("bash", path)
				cmd.Dir = t.TempDir()
				cmd.Env = append(os.Environ(),
					"POLARIS_BIN="+f.bin,
					"POLARIS_ORDER_ID=ord-1",
					"POLARIS_AGENT_ID=pilot-1",
					"POLARIS_WORKTREE="+t.TempDir(),
				)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", script, err, out)
				}

				data, err := os.ReadFile(argsFile)
				if err != nil {
					t.Fatalf("xcodebuild build/test not run: %v", err)
				}
				args := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
				has := func(arg string) bool {
					for _, a := range args {
						if a == arg {
							return true
						}
					}
					return false
				}
				for _, arg := range tt.want {
					if !has(arg) {
						t.Errorf("xcodebuild args %q lack %q", args, arg)
					}
				}
				for _, arg := range tt.notWant {
					if has(arg) {
						t.Errorf("xcodebuild args %q contain %q", args, arg)
					}
				}
			})
		}
	}
}

// TestPilotLeasesASimulatorPerHolder runs sim.sh up and down against fake
// polaris, xcrun and axe, as two agents of one order. up leases a
// simulator from Polaris, which clones it, and boots it; it never clones
// or deletes one itself, and never stores the lease id. Each holder keeps
// its udid and build output apart, so one's down leaves the other's alone.
// down releases with no lease id. With no holder, sim.sh refuses; still
// queued, up exits 3 to be run again.
func TestPilotLeasesASimulatorPerHolder(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	f := newFakePolaris(t, true)
	argsFile := fakeXcode(t)
	xcrunLog := filepath.Join(filepath.Dir(argsFile), "xcrun.log")
	writeFile(t, filepath.Join(filepath.Dir(argsFile), "xcrun"), "#!/bin/sh\necho \"$*\" >>'"+xcrunLog+"'\n")

	path, err := filepath.Abs(filepath.Join("pilot", "scripts", "sim.sh"))
	if err != nil {
		t.Fatal(err)
	}
	sim := func(holder, arg string) (string, string, error) {
		cmd := exec.Command("bash", path, arg)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID="+holder,
			"POLARIS_TASK_KEY=", "PILOT_READY_TIMEOUT=5")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return strings.TrimSpace(stdout.String()), stderr.String(), err
	}
	run := func(holder, arg string) string {
		t.Helper()
		out, stderr, err := sim(holder, arg)
		if err != nil {
			t.Fatalf("sim.sh %s as %s: %v\n%s", arg, holder, err, stderr)
		}
		return out
	}

	for _, holder := range []string{"pilot-1", "tester-1"} {
		if udid := run(holder, "up"); udid != "LEASED-UDID" {
			t.Fatalf("sim.sh up as %s printed %q, want the leased udid", holder, udid)
		}
		// Each holder's build, as build.sh would leave it.
		if err := os.MkdirAll(filepath.Join(f.state, "derived", "ord-1", holder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	work := func(holder string) string { return filepath.Join(f.state, "pilot", "ord-1", holder) }
	for _, holder := range []string{"pilot-1", "tester-1"} {
		if data, err := os.ReadFile(filepath.Join(work(holder), "udid")); err != nil || strings.TrimSpace(string(data)) != "LEASED-UDID" {
			t.Fatalf("%s's udid file = %q, %v; want LEASED-UDID", holder, data, err)
		}
		// Polaris keeps the lease id; a file holding it is how two agents
		// released each other's lease.
		if _, err := os.Stat(filepath.Join(work(holder), "lease")); !os.IsNotExist(err) {
			t.Fatalf("sim.sh up stored %s's lease id in a file", holder)
		}
	}
	xcrunCalls, _ := os.ReadFile(xcrunLog)
	if !strings.Contains(string(xcrunCalls), "simctl boot LEASED-UDID") {
		t.Fatalf("xcrun calls = %q, want the leased simulator booted", xcrunCalls)
	}
	for _, forbidden := range []string{"simctl clone", "simctl delete"} {
		if strings.Contains(string(xcrunCalls), forbidden) {
			t.Fatalf("sim.sh ran %q itself: %q", forbidden, xcrunCalls)
		}
	}

	run("pilot-1", "down")
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	if want := "sim acquire --wait --timeout 7m\nsim acquire --wait --timeout 7m\nsim release\n"; string(calls) != want {
		t.Fatalf("polaris calls = %q, want %q", calls, want)
	}

	// A profiler measuring leases the machine alone.
	exclusive := exec.Command("bash", path, "up")
	exclusive.Dir = t.TempDir()
	exclusive.Env = append(os.Environ(), "POLARIS_BIN="+f.bin, "POLARIS_ORDER_ID=ord-1", "POLARIS_AGENT_ID=profiler-2",
		"POLARIS_TASK_KEY=", "PILOT_READY_TIMEOUT=5", "SIM_EXCLUSIVE=1")
	if out, err := exclusive.CombinedOutput(); err != nil {
		t.Fatalf("SIM_EXCLUSIVE=1 sim.sh up: %v\n%s", err, out)
	}
	if calls, _ := os.ReadFile(f.calls); !strings.HasSuffix(string(calls), "sim acquire --wait --timeout 7m --exclusive\n") {
		t.Fatalf("polaris calls = %q, want an exclusive acquire last", calls)
	}
	for _, gone := range []string{filepath.Join(work("pilot-1"), "udid"), filepath.Join(f.state, "derived", "ord-1", "pilot-1")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s left after sim.sh down", gone)
		}
	}
	for _, kept := range []string{filepath.Join(work("tester-1"), "udid"), filepath.Join(f.state, "derived", "ord-1", "tester-1")} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("pilot-1's down removed tester-1's %s: %v", kept, err)
		}
	}
	// down again, with nothing leased, is harmless.
	run("pilot-1", "down")

	if _, stderr, err := sim("", "up"); err == nil || !strings.Contains(stderr, "POLARIS_AGENT_ID") {
		t.Fatalf("sim.sh up with no holder: %v, %q; want a refusal naming POLARIS_AGENT_ID", err, stderr)
	}

	// Still queued when the acquire wait ends: exit 3, ask to run up again,
	// and boot nothing.
	t.Setenv("FAKE_SIM_QUEUED", "1")
	out, stderr, err := sim("profiler-1", "up")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || out != "" || !strings.Contains(stderr, "run sim.sh up again") {
		t.Fatalf("sim.sh up while queued = %q, %v, %q; want exit 3 asking to run it again", out, err, stderr)
	}
	if _, err := os.Stat(filepath.Join(work("profiler-1"), "udid")); !os.IsNotExist(err) {
		t.Fatal("sim.sh up wrote a udid while still queued")
	}
}

// TestXcresultTestsSerially runs xcodebuild test with parallel testing off,
// so it runs on the leased simulator rather than cloning its own.
func TestXcresultTestsSerially(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	f := newFakePolaris(t, true)
	argsFile := fakeXcode(t)
	udidDir := filepath.Join(f.state, "pilot", "ord-1", "tester-1")
	if err := os.MkdirAll(udidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(udidDir, "udid"), "SIM-UDID\n")
	if _, stderr, err := runTestProof(t, f, t.TempDir(), "xcresult.sh"); err != nil {
		t.Fatalf("xcresult.sh: %v\n%s", err, stderr)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n-parallel-testing-enabled\nNO\n") {
		t.Fatalf("xcodebuild test args = %q, want -parallel-testing-enabled NO", data)
	}
}

// fakeXcode puts xcodebuild, xcrun and axe stand-ins on PATH. xcodebuild
// build or test writes its arguments, one per line, to the returned file
// and -showBuildSettings reports bundle ID com.example.app. xcrun lists no
// simulators, answers xcresulttool's summary with the recorded xcresult
// summary, and succeeds otherwise, except xccov. axe always succeeds.
func fakeXcode(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	argsFile := filepath.Join(bin, "xcodebuild-args.txt")
	summary, err := filepath.Abs(filepath.Join("test", "testdata", "xcresult", "input", "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := map[string]string{
		"xcodebuild": "#!/bin/sh\n" +
			"case \"$1\" in\n" +
			"build | test) printf '%s\\n' \"$@\" >'" + argsFile + "' ;;\n" +
			"-showBuildSettings) echo '[{\"buildSettings\":{\"WRAPPER_EXTENSION\":\"app\",\"PRODUCT_BUNDLE_IDENTIFIER\":\"com.example.app\"}}]' ;;\n" +
			"esac\n",
		"xcrun": "#!/bin/sh\n" +
			"case \"$1 $2\" in\n" +
			"'simctl list') echo '{\"devices\":{}}' ;;\n" +
			"'xcresulttool get') [ \"$4\" = summary ] && cat '" + summary + "' || exit 1 ;;\n" +
			"xccov*) exit 1 ;;\n" +
			"esac\n",
		"axe": "#!/bin/sh\n",
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return argsFile
}

// TestLandAndResolveRegistration checks that land and resolve are registered
// for the reducer under their stage kinds but hidden from the scheduler:
// only an approval or a conflict may add them.
func TestLandAndResolveRegistration(t *testing.T) {
	r := skill.Resolver{SearchPaths: []string{"."}}
	taskTypes, err := r.DiscoverTaskTypes()
	if err != nil {
		t.Fatalf("discover task types: %v", err)
	}
	registered, err := r.DiscoverRegistered()
	if err != nil {
		t.Fatalf("discover registered: %v", err)
	}
	for _, m := range taskTypes {
		if m.Name == "land" || m.Name == "resolve" {
			t.Errorf("%s: schedulable; only the reducer may add it", m.Name)
		}
	}
	kinds := map[string]string{}
	for _, m := range registered {
		kinds[m.Name] = m.Frontmatter.StageKind
	}
	for _, name := range []string{"land", "resolve"} {
		if kind, ok := kinds[name]; !ok {
			t.Errorf("%s: not registered", name)
		} else if kind != name {
			t.Errorf("%s: stage_kind = %q, want %q", name, kind, name)
		}
	}
}

// TestLandAndResolveContracts pins what Polaris depends on: land merges only
// through merge.sh, with the head guard and without --delete-branch; it
// reports through report.sh and never yields; resolve pushes with a lease
// and registers a quality note.
// remoteCaseBlock returns the `case "$REMOTE" in ... esac` lines of a file.
func remoteCaseBlock(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var block []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if len(block) == 0 && trimmed != `case "$REMOTE" in` {
			continue
		}
		block = append(block, trimmed)
		if trimmed == "esac" {
			return strings.Join(block, "\n")
		}
	}
	t.Fatalf("%s: no complete case \"$REMOTE\" in ... esac block", path)
	return ""
}

// TestResolveRejectsUnsafeRemote checks resolve's step 1 refuses an empty or
// option-like [github].remote with the same pattern land's lib.sh uses, and
// runs the snippet to prove it.
func TestResolveRejectsUnsafeRemote(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	block := remoteCaseBlock(t, filepath.Join("resolve", "SKILL.md"))
	pattern := func(b string) string {
		for _, line := range strings.Split(b, "\n") {
			if strings.HasPrefix(line, "'' |") {
				return line[:strings.Index(line, ")")+1]
			}
		}
		return ""
	}
	land := remoteCaseBlock(t, filepath.Join("land", "scripts", "lib.sh"))
	if got, want := pattern(block), pattern(land); got == "" || got != want {
		t.Fatalf("resolve's unsafe-remote pattern %q, want land's %q", got, want)
	}
	for _, tc := range []struct {
		remote string
		ok     bool
	}{
		{"origin", true},
		{"fork/upstream", true},
		{"", false},
		{"--upload-pack=x", false},
		{"-o", false},
		{"bad remote", false},
	} {
		cmd := exec.Command("bash", "-c", "REMOTE=$1\n"+block+"\necho ok", "_", tc.remote)
		out, err := cmd.CombinedOutput()
		if tc.ok && (err != nil || strings.TrimSpace(string(out)) != "ok") {
			t.Errorf("remote %q: rejected (%v, %q), want accepted", tc.remote, err, out)
		}
		if !tc.ok && (err == nil || !strings.Contains(string(out), "is not a safe remote name")) {
			t.Errorf("remote %q: accepted (%q), want rejected", tc.remote, out)
		}
	}
}

func TestLandAndResolveContracts(t *testing.T) {
	want := map[string][]string{
		"land/SKILL.md": {
			`"$S/report.sh" conflict`,
			`"$S/report.sh" ci_failed`,
			`"$S/report.sh" unaddressed_comments`,
			`"$S/report.sh" merged`,
			`"$S/merge.sh"`,
			"Never run `gh pr merge` yourself",
		},
		"land/scripts/merge.sh": {
			`gh pr merge "$PR" --squash --match-head-commit "$head" --subject "$subject" --body ""`,
			"check_subject \"$subject\"",
			`[ "$remote_head" = "$head" ]`,
			`[ "$tested" = "$head" ]`,
		},
		"land/scripts/report.sh": {
			`stage_message --payload "$payload"`,
			`{message: $m, blocking: false, outcome: $o}`,
			"merged | conflict | ci_failed | unaddressed_comments)",
		},
		"land/scripts/rebase.sh":  {"--force-with-lease", "rebase --abort"},
		"land/scripts/threads.sh": {"reviewThreads(", "isResolved"},
		"land/scripts/ci.sh":      {"statusCheckRollup", "LAND_CI_TIMEOUT:-1800", "no checks reported"},
		"resolve/SKILL.md": {
			`REMOTE=$(printf '%s' "$CONFIG" | jq -r '.remote // ""')`,
			`git rebase "$REMOTE/$BASE"`,
			`git push --force-with-lease "$REMOTE" "$BRANCH"`,
			"--kind quality",
			"stage_yield",
		},
	}
	for name, needles := range want {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s no longer contains %q", name, needle)
			}
		}
	}

	err := filepath.WalkDir("land", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		if strings.Contains(text, "stage_yield") && path != filepath.Join("land", "SKILL.md") {
			t.Errorf("%s emits stage_yield; report.sh's outcome is the land stage's only result", path)
		}
		for _, line := range strings.Split(text, "\n") {
			// SKILL.md prose names the flags it forbids; only commands count.
			if !strings.HasSuffix(path, ".sh") || !strings.Contains(line, "gh pr merge") ||
				strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			if strings.Contains(line, "--delete-branch") || strings.Contains(line, " -d") {
				t.Errorf("%s: %q deletes the branch; Polaris does that after pr_merged", path, line)
			}
			if path != filepath.Join("land", "scripts", "merge.sh") {
				t.Errorf("%s runs gh pr merge; only merge.sh may merge", path)
			}
			if !strings.Contains(line, "--match-head-commit") {
				t.Errorf("%s: %q merges without --match-head-commit", path, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	skillMD, err := os.ReadFile(filepath.Join("land", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(skillMD), "event emit") {
		t.Error("land/SKILL.md emits events itself; report.sh must be the only reporter")
	}
}

// fakeGH is a gh stand-in for the land scripts. Each call is appended to
// calls. It answers with <dir>/<key>.json, where key is the first two
// arguments joined by "-" (pr-view, pr-checks, pr-merge, api-graphql), with
// "-watch" added for --watch; pr view answers from pr-view-merged.json once
// pr merge ran. --jq is applied with jq -r, and <key>.rc sets the exit code.
//
// Like gh, it resolves the repository from GH_REPO: any other repository
// than fakeGHRepo (none, or an upstream remote gh would guess) answers 404,
// as the upstream project did in gate 54.
type fakeGH struct {
	dir, calls string
}

// fakeGHRepo is the delivery repository the fake gh serves.
const fakeGHRepo = "polaris-test/delivery"

func newFakeGH(t *testing.T) fakeGH {
	t.Helper()
	bin := t.TempDir()
	f := fakeGH{dir: t.TempDir()}
	f.calls = filepath.Join(f.dir, "calls.txt")
	script := `#!/bin/sh
echo "$*" >>"$FAKE_GH/calls.txt"
if [ "${GH_REPO:-}" != "` + fakeGHRepo + `" ]; then
	echo "GraphQL: Could not resolve to a Repository with the name '${GH_REPO:-upstream/guess}'. (HTTP 404)" >&2
	exit 1
fi
key="$1-$2"
expr=""
prev=""
for arg in "$@"; do
	[ "$arg" = --watch ] && key="$key-watch"
	[ "$prev" = --jq ] && expr=$arg
	prev=$arg
done
[ "$key" = pr-merge ] && : >"$FAKE_GH/merged"
file="$FAKE_GH/$key.json"
if [ "$key" = pr-view ] && [ -e "$FAKE_GH/merged" ]; then
	file="$FAKE_GH/pr-view-merged.json"
fi
if [ -f "$file" ]; then
	if [ -n "$expr" ]; then jq -r "$expr" "$file"; else cat "$file"; fi
fi
rc=0
[ -f "$FAKE_GH/$key.rc" ] && rc=$(cat "$FAKE_GH/$key.rc")
exit "$rc"
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return f
}

// set writes the answer for key.
func (f fakeGH) set(t *testing.T, key, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, key), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f fakeGH) readCalls(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// landRepo is a local bare remote, a clone that pushes to its main, and the
// order worktree on branch order-1, which changes a.txt and adds b.txt.
type landRepo struct {
	remote, upstream, worktree string
}

func newLandRepo(t *testing.T) landRepo {
	t.Helper()
	for _, tool := range []string{"bash", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Polaris Test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.com")
	}
	root := t.TempDir()
	r := landRepo{
		remote:   filepath.Join(root, "remote.git"),
		upstream: filepath.Join(root, "upstream"),
		worktree: filepath.Join(root, "worktree"),
	}
	runGit(t, root, "init", "--quiet", "--bare", "-b", "main", r.remote)
	runGit(t, root, "clone", "--quiet", r.remote, r.upstream)
	runGit(t, r.upstream, "checkout", "--quiet", "-b", "main")
	writeFile(t, filepath.Join(r.upstream, "a.txt"), "base\n")
	runGit(t, r.upstream, "add", ".")
	runGit(t, r.upstream, "commit", "--quiet", "-m", "base")
	runGit(t, r.upstream, "push", "--quiet", "origin", "main")

	runGit(t, root, "clone", "--quiet", r.remote, r.worktree)
	runGit(t, r.worktree, "checkout", "--quiet", "-b", "order-1")
	writeFile(t, filepath.Join(r.worktree, "a.txt"), "order\n")
	writeFile(t, filepath.Join(r.worktree, "b.txt"), "order\n")
	runGit(t, r.worktree, "add", ".")
	runGit(t, r.worktree, "commit", "--quiet", "-m", "order change")
	runGit(t, r.worktree, "push", "--quiet", "origin", "order-1")
	return r
}

// advanceMain commits file=content to the remote's main.
func (r landRepo) advanceMain(t *testing.T, file, content string) {
	t.Helper()
	writeFile(t, filepath.Join(r.upstream, file), content)
	runGit(t, r.upstream, "add", ".")
	runGit(t, r.upstream, "commit", "--quiet", "-m", "main moves "+file)
	runGit(t, r.upstream, "push", "--quiet", "origin", "main")
}

// landEnv is one land run's fakes: polaris, gh and the order worktree.
type landEnv struct {
	repo    landRepo
	polaris fakePolaris
	gh      fakeGH
	ghRepo  string // GH_REPO for the scripts; fakeGHRepo, as Polaris sets it
}

// newLandEnv sets up an order worktree whose open PR #7 targets main, and
// records it with start.sh.
func newLandEnv(t *testing.T) landEnv {
	t.Helper()
	e := landEnv{repo: newLandRepo(t), polaris: newFakePolaris(t, false), gh: newFakeGH(t), ghRepo: fakeGHRepo}
	e.setPR(t, "OPEN")
	stdout, stderr, err := e.run(t, "start.sh")
	if err != nil {
		t.Fatalf("start.sh: %v\n%s", err, stderr)
	}
	if got := strings.TrimSpace(stdout); got != "OPEN 7 main order-1" {
		t.Fatalf("start.sh = %q, want OPEN 7 main order-1", got)
	}
	return e
}

// setPR answers gh pr view with PR #7 in state, headed at the worktree's HEAD.
func (e landEnv) setPR(t *testing.T, state string) {
	t.Helper()
	head := runGit(t, e.repo.worktree, "rev-parse", "HEAD")
	e.gh.set(t, "pr-view.json", `{"number":7,"state":"`+state+`","isDraft":false,"baseRefName":"main",`+
		`"headRefName":"order-1","headRefOid":"`+head+`","mergeCommit":null,"statusCheckRollup":[]}`)
}

func (e landEnv) work() string {
	return filepath.Join(e.polaris.state, "land", "ord-1")
}

// run runs a land script as order ord-1 in session sess-1.
func (e landEnv) run(t *testing.T, script string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	skillDir, absErr := filepath.Abs("land")
	if absErr != nil {
		t.Fatal(absErr)
	}
	cmd := exec.Command("bash", append([]string{filepath.Join(skillDir, "scripts", script)}, args...)...)
	cmd.Dir = e.repo.worktree
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GH_REPO=") {
			env = append(env, kv)
		}
	}
	if e.ghRepo != "" {
		env = append(env, "GH_REPO="+e.ghRepo)
	}
	cmd.Env = append(env,
		"POLARIS_BIN="+e.polaris.bin,
		"POLARIS_ORDER_ID=ord-1",
		"POLARIS_SESSION_ID=sess-1",
		"POLARIS_WORKTREE="+e.repo.worktree,
		"POLARIS_SKILL_DIR="+skillDir,
		"FAKE_GH="+e.gh.dir,
		"LAND_CI_GRACE=0",
		"LAND_CI_INTERVAL=1",
		"LAND_MERGE_WAIT=0",
	)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	return so.String(), se.String(), err
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode()
	}
	return -1
}

// TestLandRebase checks a clean rebase lands the branch on the new main and
// pushes it, and a conflicting one is aborted and reported as conflict with
// the branch left as it was.
func TestLandRebase(t *testing.T) {
	t.Run("clean", func(t *testing.T) {
		e := newLandEnv(t)
		e.repo.advanceMain(t, "c.txt", "main\n")
		stdout, stderr, err := e.run(t, "rebase.sh")
		if err != nil {
			t.Fatalf("rebase.sh: %v\n%s", err, stderr)
		}
		head := runGit(t, e.repo.worktree, "rev-parse", "HEAD")
		if got := strings.TrimSpace(stdout); got != "rebased "+head {
			t.Fatalf("rebase.sh = %q, want rebased %s", got, head)
		}
		if remote := runGit(t, e.repo.remote, "rev-parse", "order-1"); remote != head {
			t.Fatalf("remote order-1 = %s, want the rebased head %s", remote, head)
		}
		main := runGit(t, e.repo.remote, "rev-parse", "main")
		runGit(t, e.repo.worktree, "merge-base", "--is-ancestor", main, head)
	})
	t.Run("configured remote", func(t *testing.T) {
		e := newLandEnv(t)
		runGit(t, e.repo.worktree, "remote", "rename", "origin", "fork")
		e.polaris.setGitHub(t, "fork", "main")
		e.repo.advanceMain(t, "c.txt", "main\n")
		stdout, stderr, err := e.run(t, "rebase.sh")
		if err != nil {
			t.Fatalf("rebase.sh with remote fork: %v\n%s", err, stderr)
		}
		head := runGit(t, e.repo.worktree, "rev-parse", "HEAD")
		if got := strings.TrimSpace(stdout); got != "rebased "+head {
			t.Fatalf("rebase.sh = %q, want rebased %s", got, head)
		}
		if remote := runGit(t, e.repo.remote, "rev-parse", "order-1"); remote != head {
			t.Fatalf("remote order-1 = %s, want the rebased head %s", remote, head)
		}
	})
	t.Run("unsafe remote", func(t *testing.T) {
		e := newLandEnv(t)
		e.polaris.setGitHub(t, "--upload-pack=x", "main")
		_, stderr, err := e.run(t, "rebase.sh")
		if exitCode(err) != 1 || !strings.Contains(stderr, "is not a safe remote name") {
			t.Fatalf("rebase.sh with an option-like remote: exit %d, stderr %q; want exit 1 naming the unsafe remote", exitCode(err), stderr)
		}
	})
	t.Run("conflict", func(t *testing.T) {
		e := newLandEnv(t)
		before := runGit(t, e.repo.worktree, "rev-parse", "HEAD")
		e.repo.advanceMain(t, "a.txt", "main\n")
		stdout, _, err := e.run(t, "rebase.sh")
		if exitCode(err) != 2 || strings.TrimSpace(stdout) != "conflict" {
			t.Fatalf("rebase.sh = %q (exit %d), want conflict with exit 2", stdout, exitCode(err))
		}
		if head := runGit(t, e.repo.worktree, "rev-parse", "HEAD"); head != before {
			t.Fatalf("HEAD = %s, want the branch unchanged at %s", head, before)
		}
		if status := runGit(t, e.repo.worktree, "status", "--porcelain"); status != "" {
			t.Fatalf("worktree not clean after the abort:\n%s", status)
		}
		if remote := runGit(t, e.repo.remote, "rev-parse", "order-1"); remote != before {
			t.Fatalf("remote order-1 = %s, want it untouched at %s", remote, before)
		}
	})
}

// TestLandChecks checks checks.sh runs the test skill's runner on HEAD and
// stamps the result with it.
func TestLandChecks(t *testing.T) {
	e := newLandEnv(t)
	stdout, stderr, err := e.run(t, "checks.sh")
	if err != nil {
		t.Fatalf("checks.sh: %v\n%s", err, stderr)
	}
	if !strings.HasPrefix(stdout, "none: 0 passed, 0 failed") {
		t.Fatalf("checks.sh = %q, want the none runner's totals", stdout)
	}
	sha, err := os.ReadFile(filepath.Join(e.work(), "tests.sha"))
	if err != nil {
		t.Fatal(err)
	}
	if head := runGit(t, e.repo.worktree, "rev-parse", "HEAD"); strings.TrimSpace(string(sha)) != head {
		t.Fatalf("tests.sha = %q, want HEAD %s", sha, head)
	}
}

// TestLandCI covers the three CI results: no checks after the grace period,
// passing checks, and failing checks listed by name.
func TestLandCI(t *testing.T) {
	e := newLandEnv(t)
	stdout, stderr, err := e.run(t, "ci.sh")
	if err != nil || strings.TrimSpace(stdout) != "none" {
		t.Fatalf("no checks: ci.sh = %q, %v\n%s", stdout, err, stderr)
	}
	if strings.Contains(e.gh.readCalls(t), "pr checks") {
		t.Fatal("ci.sh polled checks the PR does not have")
	}

	e.gh.set(t, "pr-view.json", `{"statusCheckRollup":[{"name":"test"}]}`)
	e.gh.set(t, "pr-checks.json", `[{"name":"test","bucket":"pass","link":"https://ci/1"},{"name":"docs","bucket":"skipping","link":""}]`)
	stdout, stderr, err = e.run(t, "ci.sh")
	if err != nil || strings.TrimSpace(stdout) != "passed" {
		t.Fatalf("passing: ci.sh = %q, %v\n%s", stdout, err, stderr)
	}

	// gh exits 1 when a check failed; the JSON still lists them.
	e.gh.set(t, "pr-checks.rc", "1")
	e.gh.set(t, "pr-checks.json", `[{"name":"test","bucket":"fail","link":"https://ci/1"},{"name":"lint","bucket":"pass","link":"https://ci/2"}]`)
	stdout, _, err = e.run(t, "ci.sh")
	if exitCode(err) != 1 || stdout != "failed\nFAIL test https://ci/1\n" {
		t.Fatalf("failing: ci.sh = %q (exit %d), want the failed check", stdout, exitCode(err))
	}
	if strings.Contains(e.gh.readCalls(t), "--watch") {
		t.Fatal("ci.sh used gh pr checks --watch, which has no time limit")
	}
}

// TestLandCITimeout checks that checks that stay pending end in timeout at
// the limit, and that a second run for the same head keeps the first run's
// deadline instead of starting a new one.
func TestLandCITimeout(t *testing.T) {
	e := newLandEnv(t)
	e.gh.set(t, "pr-view.json", `{"statusCheckRollup":[{"name":"test"}]}`)
	e.gh.set(t, "pr-checks.rc", "8")
	e.gh.set(t, "pr-checks.json", `[{"name":"test","bucket":"pending","link":"https://ci/1"},{"name":"lint","bucket":"pass","link":"https://ci/2"}]`)

	t.Setenv("LAND_CI_TIMEOUT", "0")
	stdout, _, err := e.run(t, "ci.sh")
	if exitCode(err) != 4 || stdout != "timeout\nPENDING test https://ci/1\n" {
		t.Fatalf("pending: ci.sh = %q (exit %d), want timeout with exit 4", stdout, exitCode(err))
	}

	t.Setenv("LAND_CI_TIMEOUT", "3600")
	stdout, _, err = e.run(t, "ci.sh")
	if exitCode(err) != 4 || !strings.HasPrefix(stdout, "timeout\n") {
		t.Fatalf("rerun: ci.sh = %q (exit %d), want the first deadline kept", stdout, exitCode(err))
	}
}

// TestLandGuards checks report.sh refuses a failure outcome once merge.sh
// merged, and merge.sh refuses to merge from a dirty tree.
func TestLandGuards(t *testing.T) {
	t.Run("report after merge", func(t *testing.T) {
		e := newLandEnv(t)
		if _, stderr, err := e.run(t, "checks.sh"); err != nil {
			t.Fatalf("checks.sh: %v\n%s", err, stderr)
		}
		e.gh.set(t, "pr-view-merged.json", `{"state":"MERGED","mergeCommit":{"oid":"`+strings.Repeat("ef", 20)+`"}}`)
		if _, stderr, err := e.run(t, "merge.sh", landSubject); err != nil {
			t.Fatalf("merge.sh: %v\n%s", err, stderr)
		}
		for _, outcome := range []string{"conflict", "ci_failed", "unaddressed_comments"} {
			if _, stderr, err := e.run(t, "report.sh", outcome, "x"); err == nil || !strings.Contains(stderr, "report merged, not "+outcome) {
				t.Fatalf("report.sh %s after a merge: %v\n%s", outcome, err, stderr)
			}
		}
		if _, err := os.Stat(e.polaris.calls); !os.IsNotExist(err) {
			t.Fatal("a refused report still emitted an event")
		}
	})
	t.Run("merge from a dirty tree", func(t *testing.T) {
		e := newLandEnv(t)
		if _, stderr, err := e.run(t, "checks.sh"); err != nil {
			t.Fatalf("checks.sh: %v\n%s", err, stderr)
		}
		writeFile(t, filepath.Join(e.repo.worktree, "a.txt"), "uncommitted\n")
		if _, stderr, err := e.run(t, "merge.sh", landSubject); err == nil || !strings.Contains(stderr, "uncommitted changes") {
			t.Fatalf("merge.sh on a dirty tree: %v\n%s", err, stderr)
		}
		if strings.Contains(e.gh.readCalls(t), "pr merge") {
			t.Fatal("merge.sh called gh pr merge from a dirty tree")
		}
	})
}

// TestLandThreads checks an unresolved review thread is listed and a fully
// resolved PR passes.
func TestLandThreads(t *testing.T) {
	e := newLandEnv(t)
	e.gh.set(t, "api-graphql.json", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[
		{"isResolved":true,"path":"a.txt","line":1,"comments":{"nodes":[{"url":"https://gh/1"}]}},
		{"isResolved":false,"path":"b.txt","line":2,"comments":{"nodes":[{"url":"https://gh/2"}]}}]}}}}}`)
	stdout, _, err := e.run(t, "threads.sh")
	if exitCode(err) != 3 || stdout != "unresolved\nb.txt:2 https://gh/2\n" {
		t.Fatalf("threads.sh = %q (exit %d), want the unresolved thread with exit 3", stdout, exitCode(err))
	}
	if !strings.Contains(e.gh.readCalls(t), "number=7") {
		t.Fatalf("threads.sh did not query PR 7:\n%s", e.gh.readCalls(t))
	}

	e.gh.set(t, "api-graphql.json", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	stdout, stderr, err := e.run(t, "threads.sh")
	if err != nil || strings.TrimSpace(stdout) != "resolved" {
		t.Fatalf("threads.sh = %q, %v\n%s", stdout, err, stderr)
	}
}

// TestLandUsesGHRepo checks the land scripts name the delivery repository
// from GH_REPO: threads.sh passes its owner and name to the GraphQL query
// rather than gh's {owner}/{repo} guess, and every gh script refuses to run
// without GH_REPO instead of letting gh pick another remote.
func TestLandUsesGHRepo(t *testing.T) {
	e := newLandEnv(t)
	e.gh.set(t, "api-graphql.json", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	if stdout, stderr, err := e.run(t, "threads.sh"); err != nil || strings.TrimSpace(stdout) != "resolved" {
		t.Fatalf("threads.sh = %q, %v\n%s", stdout, err, stderr)
	}
	calls := e.gh.readCalls(t)
	if !strings.Contains(calls, "owner=polaris-test") || !strings.Contains(calls, "repo=delivery") {
		t.Fatalf("threads.sh did not query the GH_REPO repository:\n%s", calls)
	}
	if strings.Contains(calls, "{owner}") || strings.Contains(calls, "{repo}") {
		t.Fatalf("threads.sh left the repository to gh's guess:\n%s", calls)
	}

	for _, ghRepo := range []string{"", "upstream", "a/b/c"} {
		bad := e
		bad.ghRepo = ghRepo
		for _, script := range []string{"start.sh", "threads.sh", "ci.sh"} {
			before := e.gh.readCalls(t)
			_, stderr, err := bad.run(t, script)
			if exitCode(err) != 1 || !strings.Contains(stderr, "GH_REPO") {
				t.Errorf("%s with GH_REPO=%q: exit %d, stderr %q; want exit 1 naming GH_REPO", script, ghRepo, exitCode(err), stderr)
			}
			if after := e.gh.readCalls(t); after != before {
				t.Errorf("%s with GH_REPO=%q called gh:\n%s", script, ghRepo, strings.TrimPrefix(after, before))
			}
		}
	}
}

// landSubject is a valid squash subject for merge.sh.
const landSubject = "feat: add the order change (closes #7)"

// TestLandMergeSubject checks merge.sh refuses a squash subject outside the
// one-line format, or one that mentions AI, before it reads anything or
// asks gh, and accepts valid ones.
func TestLandMergeSubject(t *testing.T) {
	e := newLandEnv(t)
	if _, stderr, err := e.run(t, "checks.sh"); err != nil {
		t.Fatalf("checks.sh: %v\n%s", err, stderr)
	}
	bad := map[string]string{
		"Fix: capital type":                   "is not",
		"fix: Capital subject":                "is not",
		"fix(land): scoped":                   "is not",
		"feat!: breaking":                     "is not",
		"fix: trailing period.":               "is not",
		"update: unknown type":                "is not",
		"fix:no space":                        "is not",
		"fix: two\nlines":                     "more than one line",
		"fix: " + strings.Repeat("a", 67):     "over 71",
		"feat: add claude support":            `mentions "claude"`,
		"fix: thanks copilot":                 `mentions "copilot"`,
		"chore: bump 🤖 deps":                  `mentions "🤖"`,
		"docs: via noreply@ANTHROPIC.com fix": `mentions "anthropic"`,
	}
	for subject, want := range bad {
		_, stderr, err := e.run(t, "merge.sh", subject)
		if err == nil || !strings.Contains(stderr, want) {
			t.Errorf("merge.sh %q: %v, stderr %q; want a refusal containing %q", subject, err, stderr, want)
		}
	}
	if _, stderr, err := e.run(t, "merge.sh"); err == nil || !strings.Contains(stderr, "usage") {
		t.Errorf("merge.sh without a subject: %v\n%s", err, stderr)
	}
	if strings.Contains(e.gh.readCalls(t), "pr merge") {
		t.Fatal("merge.sh called gh pr merge with an invalid subject")
	}

	for _, subject := range []string{landSubject, "fix: x", "ci: " + strings.Repeat("a", 67)} {
		ok := newLandEnv(t)
		if _, stderr, err := ok.run(t, "checks.sh"); err != nil {
			t.Fatalf("checks.sh: %v\n%s", err, stderr)
		}
		ok.gh.set(t, "pr-view-merged.json", `{"state":"MERGED","mergeCommit":{"oid":"`+strings.Repeat("ab", 20)+`"}}`)
		if _, stderr, err := ok.run(t, "merge.sh", subject); err != nil {
			t.Errorf("merge.sh %q: %v\n%s", subject, err, stderr)
		}
		if calls := ok.gh.readCalls(t); !strings.Contains(calls, "--subject "+subject+" --body \n") {
			t.Errorf("merge.sh %q: gh calls lack the subject:\n%s", subject, calls)
		}
	}
}

// TestLandMergeSubjectMatchesCommitPolicy checks merge.sh's subject check
// and Go's commitmsg agree, including on the one-character minimum. A
// subject merge.sh accepts passes its check and fails later, outside a
// Polaris session, without a "merge subject" error.
func TestLandMergeSubjectMatchesCommitPolicy(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	script, err := filepath.Abs(filepath.Join("land", "scripts", "merge.sh"))
	if err != nil {
		t.Fatal(err)
	}
	subjects := []string{
		"fix: x", "fix: 1", "fix: ", "fix: .", "fix: X", "fix: a.", "fix: a\t", "fix: ab",
		"feat: add login (closes #12)", "fix(scope): x", "feat!: x", "Fix: x", "update: x",
		"chore: " + strings.Repeat("a", 64), "chore: " + strings.Repeat("a", 65),
		"feat: add cursor support", "fix: drop the codex step",
	}
	for _, subject := range subjects {
		cmd := exec.Command("bash", script, subject)
		cmd.Env = append(os.Environ(), "POLARIS_ORDER_ID=", "POLARIS_BIN=/nonexistent/polaris")
		out, _ := cmd.CombinedOutput()
		scriptOK := !strings.Contains(string(out), "merge subject")
		goOK := commitmsg.Check(subject) == nil && len(commitmsg.Mentions(subject)) == 0
		if scriptOK != goOK {
			t.Errorf("%q: merge.sh accepts = %v, commitmsg accepts = %v (merge.sh said %q)", subject, scriptOK, goOK, out)
		}
	}
}

// TestLandMerge checks merge.sh's guards stop a merge before gh is asked,
// and that a guarded merge pins the head, keeps the branch and writes the
// coverage baseline under the merge commit.
func TestLandMerge(t *testing.T) {
	e := newLandEnv(t)
	head := runGit(t, e.repo.worktree, "rev-parse", "HEAD")

	if _, stderr, err := e.run(t, "merge.sh", landSubject); err == nil || !strings.Contains(stderr, "run checks.sh") {
		t.Fatalf("merge.sh without checks: %v\n%s", err, stderr)
	}
	if _, stderr, err := e.run(t, "checks.sh"); err != nil {
		t.Fatalf("checks.sh: %v\n%s", err, stderr)
	}

	e.gh.set(t, "pr-view.json", `{"state":"OPEN","headRefOid":"0000000000000000000000000000000000000000"}`)
	if _, stderr, err := e.run(t, "merge.sh", landSubject); err == nil || !strings.Contains(stderr, "someone else pushed") {
		t.Fatalf("merge.sh with a moved head: %v\n%s", err, stderr)
	}
	if strings.Contains(e.gh.readCalls(t), "pr merge") {
		t.Fatal("merge.sh called gh pr merge although a guard failed")
	}

	mergeSHA := strings.Repeat("ab", 20)
	e.setPR(t, "OPEN")
	e.gh.set(t, "pr-view-merged.json", `{"state":"MERGED","mergeCommit":{"oid":"`+mergeSHA+`"}}`)
	stdout, stderr, err := e.run(t, "merge.sh", landSubject)
	if err != nil {
		t.Fatalf("merge.sh: %v\n%s", err, stderr)
	}
	if got := strings.TrimSpace(stdout); got != "merged "+mergeSHA {
		t.Fatalf("merge.sh = %q, want merged %s", got, mergeSHA)
	}
	calls := e.gh.readCalls(t)
	// The fake gh logs "$*", so the empty --body shows as a trailing space.
	if !strings.Contains(calls, "pr merge 7 --squash --match-head-commit "+head+" --subject "+landSubject+" --body \n") {
		t.Fatalf("gh calls lack the guarded one-line merge:\n%s", calls)
	}
	if strings.Contains(calls, "--delete-branch") {
		t.Fatalf("merge.sh deleted the branch:\n%s", calls)
	}
	baseline, err := os.ReadFile(filepath.Join(e.polaris.state, "proof-baseline", mergeSHA+".json"))
	if err != nil {
		t.Fatalf("coverage baseline: %v", err)
	}
	tests, err := os.ReadFile(filepath.Join(e.work(), "tests.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(baseline, tests) {
		t.Fatalf("baseline = %s, want the checks result %s", baseline, tests)
	}

	if stdout, stderr, err := e.run(t, "report.sh", "merged", "Squash-merged PR #7"); err != nil {
		t.Fatalf("report.sh merged = %q: %v\n%s", stdout, err, stderr)
	}
}

// TestLandReport checks report.sh emits one non-blocking stage_message with
// the outcome, exits non-zero for every outcome but merged, refuses a second
// report, and refuses merged when nothing was merged.
func TestLandReport(t *testing.T) {
	e := newLandEnv(t)
	if _, stderr, err := e.run(t, "report.sh", "pushed", "x"); err == nil || !strings.Contains(stderr, "unknown outcome") {
		t.Fatalf("unknown outcome: %v\n%s", err, stderr)
	}
	if _, stderr, err := e.run(t, "report.sh", "merged", "x"); err == nil || !strings.Contains(stderr, "no merge recorded") {
		t.Fatalf("merged without a merge: %v\n%s", err, stderr)
	}

	stdout, _, err := e.run(t, "report.sh", "conflict", `Rebase conflicted in "a.txt"`)
	if exitCode(err) != 1 || strings.TrimSpace(stdout) != "reported conflict" {
		t.Fatalf("report.sh conflict = %q (exit %d), want reported with exit 1", stdout, exitCode(err))
	}
	calls, err := os.ReadFile(e.polaris.calls)
	if err != nil {
		t.Fatal(err)
	}
	want := `event emit --session sess-1 stage_message --payload ` +
		`{"message":"Rebase conflicted in \"a.txt\"","blocking":false,"outcome":"conflict"}` + "\n"
	if string(calls) != want {
		t.Fatalf("polaris calls:\n%q\nwant:\n%q", calls, want)
	}

	if _, stderr, err := e.run(t, "report.sh", "ci_failed", "again"); err == nil || !strings.Contains(stderr, "already reported conflict") {
		t.Fatalf("second report: %v\n%s", err, stderr)
	}
}

// TestLandStartMerged checks a PR an earlier attempt merged is recorded, so
// the stage can report merged without merging again.
func TestLandStartMerged(t *testing.T) {
	e := newLandEnv(t)
	mergeSHA := strings.Repeat("cd", 20)
	e.gh.set(t, "pr-view.json", `{"number":7,"state":"MERGED","isDraft":false,"baseRefName":"main",`+
		`"headRefName":"order-1","headRefOid":"x","mergeCommit":{"oid":"`+mergeSHA+`"}}`)
	stdout, stderr, err := e.run(t, "start.sh")
	if err != nil || strings.TrimSpace(stdout) != "MERGED 7 "+mergeSHA {
		t.Fatalf("start.sh = %q, %v\n%s", stdout, err, stderr)
	}
	if _, stderr, err := e.run(t, "report.sh", "ci_failed", "x"); err == nil || !strings.Contains(stderr, "report merged") {
		t.Fatalf("ci_failed on a merged PR: %v\n%s", err, stderr)
	}
	if _, stderr, err := e.run(t, "report.sh", "merged", "already merged"); err != nil {
		t.Fatalf("report.sh merged: %v\n%s", err, stderr)
	}
}

// scheduleExampleOrders parses every json block in the schedule skill's
// examples the way the loop parses orders-next.json.
func scheduleExampleOrders(t *testing.T) []orderx.Order {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("schedule", "references", "examples.md"))
	if err != nil {
		t.Fatal(err)
	}
	var orders []orderx.Order
	for _, block := range regexp.MustCompile("(?s)```json\\r?\\n(.*?)```").FindAllSubmatch(data, -1) {
		compact, err := orderx.ParseCompactOrders(block[1])
		if err != nil {
			t.Fatalf("parse example: %v\n%s", err, block[1])
		}
		of, err := orderx.ExpandCompactOrders(compact)
		if err != nil {
			t.Fatalf("expand example: %v", err)
		}
		orders = append(orders, of.Orders...)
	}
	if len(orders) == 0 {
		t.Fatal("schedule examples have no orders")
	}
	return orders
}

// TestScheduleExamplesDrive checks that every example order has the one
// stage Polaris runs, drive, so the scheduler is never shown a stage list.
func TestScheduleExamplesDrive(t *testing.T) {
	for _, order := range scheduleExampleOrders(t) {
		if len(order.Stages) != 1 || order.Stages[0].TaskKey != "drive" {
			t.Errorf("order %q stages = %+v, want the one drive stage", order.ID, order.Stages)
		}
	}
}

// schedulingJargon is wording that marks a rationale as the scheduler's
// placement reasoning rather than a summary for the PR reviewer.
var schedulingJargon = []string{
	"pipeline", "proof.ios", "[proof.ios]", "blocked", "unblocked", "priority",
	"cheapest", "sonnet", "opus", "needs-plan", "one-plan-at-a-time",
	"foundation-before-feature", "todo item", "backlog item", ";",
}

// TestScheduleExamplesRationaleIsReviewerSummary checks that every example
// rationale reads as the PR's Summary: one or two whole sentences on what
// the order delivers, with no scheduling mechanics.
func TestScheduleExamplesRationaleIsReviewerSummary(t *testing.T) {
	for _, order := range scheduleExampleOrders(t) {
		rationale := strings.TrimSpace(order.Rationale)
		if rationale == "" {
			t.Errorf("order %q: no rationale", order.ID)
			continue
		}
		if first := rationale[:1]; first != strings.ToUpper(first) || !strings.HasSuffix(rationale, ".") {
			t.Errorf("order %q: rationale %q is not a capitalised sentence", order.ID, rationale)
		}
		if sentences := strings.Count(rationale, ". ") + 1; sentences > 2 {
			t.Errorf("order %q: rationale has %d sentences, want at most 2", order.ID, sentences)
		}
		lower := strings.ToLower(rationale)
		for _, word := range schedulingJargon {
			if strings.Contains(lower, word) {
				t.Errorf("order %q: rationale %q has scheduling mechanics (%q)", order.ID, rationale, word)
			}
		}
	}
}

// TestSchedulePipelineContracts pins the scheduling rules and the stage
// contracts the delivery pipeline depends on.
func TestSchedulePipelineContracts(t *testing.T) {
	want := map[string][]string{
		"schedule/SKILL.md": {
			"`blocked_by`",
			"Never amend `in_review` or `landing` orders",
			"The order `id` is the issue `id`, exactly",
			"slug `id`",
			"no tracker effects",
			"`{\"do\": \"drive\", \"runtime\": \"process\"}`",
			"Never schedule `land` or `resolve`",
			"**`rationale` is for the reviewer.**",
			"Leave scheduling mechanics out of it",
		},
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

	banned := []string{
		"parallel stage", "Parallelizing", "\"group\"", "adapter",
		"a commit other than `HEAD`", "add oops stage", "merge_failed", "merge.conflict",
	}
	for _, path := range []string{
		"schedule/SKILL.md", "schedule/references/examples.md",
		"schedule/references/events.md", "drive/SKILL.md",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, needle := range banned {
			if strings.Contains(string(data), needle) {
				t.Errorf("%s still contains %q", path, needle)
			}
		}
	}
}

// TestScheduleEventNames checks that every internal event the schedule skill
// names is a loop event type the scheduler can actually see in mise
// recent_events, which come from loop-events.ndjson.
func TestScheduleEventNames(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "event", "loop_event.go"))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`LoopEventType = "([^"]+)"`).FindAllSubmatch(src, -1) {
		known[string(m[1])] = true
	}
	if len(known) == 0 {
		t.Fatal("no loop event types found in event/loop_event.go")
	}

	catalog, err := os.ReadFile(filepath.Join("schedule", "references", "events.md"))
	if err != nil {
		t.Fatal(err)
	}
	internal, _, ok := strings.Cut(string(catalog), "## External Events")
	if !ok {
		t.Fatal("events.md has no External Events section")
	}
	rows := regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllStringSubmatch(internal, -1)
	if len(rows) == 0 {
		t.Fatal("events.md lists no internal events")
	}
	for _, row := range rows {
		if !known[row[1]] {
			t.Errorf("events.md: %q is not a loop event type", row[1])
		}
	}

	skillText, err := os.ReadFile(filepath.Join("schedule", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(skillText), "### Using Events")
	if !ok {
		t.Fatal("schedule/SKILL.md has no Using Events section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	// ci.failed is the example of an external, user-emitted event.
	external := map[string]bool{"ci.failed": true}
	for _, m := range regexp.MustCompile("`([a-z_]+\\.[a-z_]+)`").FindAllStringSubmatch(section, -1) {
		if !known[m[1]] && !external[m[1]] {
			t.Errorf("schedule/SKILL.md Using Events: %q is not a loop event type", m[1])
		}
	}
}
