// Package skills_test checks the shared skills library that polaris skills
// install links into ~/.polaris/skills. Script golden tests for library
// skills live here too.
package skills_test

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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

// TestLibraryStageKinds pins each delivery skill's stage_kind. quality is a
// proof stage so it runs again after rework.
func TestLibraryStageKinds(t *testing.T) {
	want := map[string]string{
		"schedule": "",
		"plan":     "work",
		"execute":  "work",
		"reflect":  "work",
		"quality":  "proof",
		// verify-ios runs again after rework, so each round's proof is fresh.
		"verify-ios": "proof",
		"test-proof": "proof",
	}
	for name, kind := range want {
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
		if fm.StageKind != kind {
			t.Errorf("%s: stage_kind = %q, want %q", name, fm.StageKind, kind)
		}
		if !fm.IsTaskType() {
			t.Errorf("%s: missing schedule frontmatter; the scheduler must still see it", name)
		}
	}
}

// TestDocsAndReviseRegistration checks that docs is a schedulable proof stage
// and that revise is registered for the reducer but hidden from the
// scheduler, which must never add a rework stage itself.
func TestDocsAndReviseRegistration(t *testing.T) {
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

	if fm, ok := schedulable["docs"]; !ok {
		t.Error("docs: not schedulable")
	} else if fm.StageKind != "proof" {
		t.Errorf("docs: stage_kind = %q, want proof so it runs again after rework", fm.StageKind)
	}
	if _, ok := schedulable["revise"]; ok {
		t.Error("revise: schedulable; only the reducer may add it")
	}
	if fm, ok := stages["revise"]; !ok {
		t.Error("revise: not registered")
	} else if fm.StageKind != "revise" {
		t.Errorf("revise: stage_kind = %q, want revise", fm.StageKind)
	}
}

// TestDocsAndReviseContracts pins the commands and markers other parts of
// Polaris depend on: the docs proof registration, and the reply marker that
// keeps revise from treating Polaris's own comments as feedback.
func TestDocsAndReviseContracts(t *testing.T) {
	want := map[string][]string{
		"docs": {
			"--kind docs",
			"--meta-json",
			"No docs impact: ",
			"stage_yield",
		},
		"revise": {
			"gh pr view \"$PR\" --json comments,reviews",
			"repos/{owner}/{repo}/pulls/$PR/comments\" --paginate",
			"reviewThreads(",
			"isResolved",
			"pulls/$PR/comments/<thread>/replies",
			"<!-- polaris:reply -->",
			"contains(\\\"<!-- polaris:\\\") | not",
			"stage_yield",
		},
	}
	for name, needles := range want {
		data, err := os.ReadFile(filepath.Join(name, "SKILL.md"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s: SKILL.md no longer contains %q", name, needle)
			}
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
	script, absErr := filepath.Abs(filepath.Join("verify-ios", "scripts", "split-flow.sh"))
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

// fakePolaris is a polaris stand-in for the test-proof scripts: `proof
// config --json` prints a config rooted at state, and every other call is
// appended to calls, one line of arguments each.
type fakePolaris struct {
	bin, state, calls string
}

func newFakePolaris(t *testing.T, ios bool) fakePolaris {
	t.Helper()
	dir := t.TempDir()
	f := fakePolaris{
		bin:   filepath.Join(dir, "polaris"),
		state: filepath.Join(dir, "state"),
		calls: filepath.Join(dir, "calls.txt"),
	}
	iosJSON := "null"
	if ios {
		iosJSON = `{"workspace":"","project":"App.xcodeproj","scheme":"App","bundle_id":"","golden_simulator":"iPhone"}`
	}
	config := `{"ios":` + iosJSON + `,"flows_dir":"` + f.state + `/../flows","state_dir":"` + f.state +
		`","proof_dir":null,"baseline_dir":"` + f.state + `/proof-baseline"}`
	script := "#!/bin/sh\n" +
		"if [ \"$1 $2 $3\" = \"proof config --json\" ]; then\n" +
		"  echo '" + config + "'\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo \"$*\" >>'" + f.calls + "'\n"
	if err := os.WriteFile(f.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// runTestProof runs a test-proof script as order ord-1 in worktree.
func runTestProof(t *testing.T, f fakePolaris, worktree, script string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, lookErr := exec.LookPath(tool); lookErr != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	path, absErr := filepath.Abs(filepath.Join("test-proof", "scripts", script))
	if absErr != nil {
		t.Fatal(absErr)
	}
	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"POLARIS_BIN="+f.bin,
		"POLARIS_ORDER_ID=ord-1",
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
			dir := filepath.Join("test-proof", "testdata", tc.name)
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
	input, err := filepath.Abs(filepath.Join("test-proof", "testdata", "gotest", "input"))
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
