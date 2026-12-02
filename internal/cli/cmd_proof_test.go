package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/proof"
)

// proofSession simulates a dispatched agent session: a main project holding
// .polaris/config.toml, and a separate git worktree the agent runs in. It
// sets the session env vars and chdirs into worktree/sub, restoring the
// working directory afterwards. Tests using it cannot run in parallel.
type proofSession struct {
	project  string
	worktree string
	caller   string
	head     string
}

func newProofSession(t *testing.T) proofSession {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := proofSession{
		project:  filepath.Join(base, "project"),
		worktree: filepath.Join(base, "wt"),
	}
	s.caller = filepath.Join(s.worktree, "sub")
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"), "mode = \"supervised\"\n")
	writeTestFile(t, filepath.Join(s.worktree, "tracked.txt"), "v1")
	if err := os.MkdirAll(s.caller, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, s.worktree, "init", "-q")
	gitT(t, s.worktree, "add", ".")
	gitT(t, s.worktree, "commit", "-q", "-m", "init")
	s.head = gitT(t, s.worktree, "rev-parse", "HEAD")

	if err := os.Chdir(s.caller); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLARIS_PROJECT_DIR", s.project)
	t.Setenv("POLARIS_ORDER_ID", "order-7")
	t.Setenv("POLARIS_TASK_KEY", "verify")
	t.Setenv("POLARIS_WORKTREE", s.worktree)
	return s
}

func (s proofSession) proofDir() string {
	return filepath.Join(s.project, ".polaris", "state", "proof", "order-7")
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// runProofCmd runs `polaris proof args...` like a fresh process would: the
// working directory PersistentPreRunE changes is restored afterwards.
func runProofCmd(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(cwd); err != nil {
			t.Fatal(err)
		}
	}()
	root := NewRootCmd(Build{})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"proof"}, args...))
	err = root.Execute()
	return out.String(), err
}

func readTestManifest(t *testing.T, dir string) proof.Manifest {
	t.Helper()
	m, err := proof.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestProofAddRequiresOrderID(t *testing.T) {
	newProofSession(t)
	t.Setenv("POLARIS_ORDER_ID", "")
	writeTestFile(t, "demo.png", "png")

	_, err := runProofCmd(t, "", "add", "demo.png", "--kind", "screenshot", "--title", "X")
	if !errors.Is(err, errNoSession) {
		t.Fatalf("err = %v, want errNoSession", err)
	}
	if !strings.Contains(err.Error(), "run inside a Polaris session") {
		t.Fatalf("err = %q lacks the session hint", err)
	}
}

func TestProofAddFromWorktreeWritesMainProjectState(t *testing.T) {
	s := newProofSession(t)
	// Relative to the caller's directory (wt/sub), not the project dir that
	// PersistentPreRunE changes into.
	writeTestFile(t, filepath.Join(s.caller, "demo.png"), "png-bytes")

	if _, err := runProofCmd(t, "", "add", "demo.png", "--kind", "screenshot", "--title", "X", "--caption", "c"); err != nil {
		t.Fatalf("proof add: %v", err)
	}

	m := readTestManifest(t, s.proofDir())
	if m.OrderID != "order-7" || len(m.Items) != 1 {
		t.Fatalf("manifest = %+v", m)
	}
	it := m.Items[0]
	if it.Kind != proof.KindScreenshot || it.Title != "X" || it.Caption != "c" {
		t.Fatalf("item = %+v", it)
	}
	if it.SHA != s.head {
		t.Fatalf("SHA = %q, want worktree HEAD %q", it.SHA, s.head)
	}
	if it.Stage != "verify" {
		t.Fatalf("Stage = %q, want POLARIS_TASK_KEY", it.Stage)
	}
	if it.Meta != nil {
		t.Fatalf("Meta = %v, want none (clean tree; the proof file itself is ignored)", it.Meta)
	}
	data, err := os.ReadFile(filepath.Join(s.proofDir(), it.File))
	if err != nil || string(data) != "png-bytes" {
		t.Fatalf("media = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(s.worktree, ".polaris")); !os.IsNotExist(err) {
		t.Fatalf("proof add wrote into the worktree: %v", err)
	}
}

// TestProofAddRecordsTheAgentAndSession stamps each item with the agent and
// session that made it, so the proof is matched to its maker.
func TestProofAddRecordsTheAgentAndSession(t *testing.T) {
	s := newProofSession(t)
	t.Setenv("POLARIS_AGENT_ID", "tester-1")
	t.Setenv("POLARIS_SESSION_ID", "s-tester-1")
	writeTestFile(t, filepath.Join(s.caller, "demo.png"), "png-bytes")

	if _, err := runProofCmd(t, "", "add", "demo.png", "--kind", "screenshot", "--title", "X"); err != nil {
		t.Fatalf("proof add: %v", err)
	}
	it := readTestManifest(t, s.proofDir()).Items[0]
	if it.AgentID != "tester-1" || it.SessionID != "s-tester-1" {
		t.Fatalf("item = %+v, want agent tester-1 in session s-tester-1", it)
	}
}

func TestProofAddMarksDirtyTree(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.worktree, "tracked.txt"), "uncommitted")
	writeTestFile(t, filepath.Join(s.caller, "notes.md"), "# notes")

	if _, err := runProofCmd(t, "", "add", "notes.md", "--kind", "docs", "--title", "Docs", "--stage", "docs"); err != nil {
		t.Fatalf("proof add: %v", err)
	}
	it := readTestManifest(t, s.proofDir()).Items[0]
	if it.Meta["dirty"] != true {
		t.Fatalf("Meta = %v, want dirty=true", it.Meta)
	}
	if it.Stage != "docs" {
		t.Fatalf("Stage = %q, want --stage override", it.Stage)
	}
}

func TestProofAddMetaJSON(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.caller, "results.json"), "{}")
	writeTestFile(t, filepath.Join(s.caller, "meta.json"), `{"passed": 3, "failed": 1}`)

	if _, err := runProofCmd(t, "", "add", "results.json", "--kind", "tests", "--title", "T", "--meta-json", "meta.json"); err != nil {
		t.Fatalf("proof add with meta file: %v", err)
	}
	if _, err := runProofCmd(t, `{"passed": 5, "failed": 0}`, "add", "results.json", "--kind", "tests", "--title", "T2", "--meta-json", "-"); err != nil {
		t.Fatalf("proof add with meta stdin: %v", err)
	}
	items := readTestManifest(t, s.proofDir()).Items
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[0].Meta["passed"] != float64(3) || items[0].Meta["dirty"] != nil {
		t.Fatalf("file meta = %v (meta file must not mark the tree dirty)", items[0].Meta)
	}
	if items[1].Meta["passed"] != float64(5) {
		t.Fatalf("stdin meta = %v", items[1].Meta)
	}

	if _, err := runProofCmd(t, "[1]", "add", "results.json", "--kind", "tests", "--title", "T3", "--meta-json", "-"); err == nil {
		t.Fatal("non-object meta accepted")
	}
	// As tester-4 registered ALE-4's last run: a tests item with no
	// counts, which left its PR row empty.
	if _, err := runProofCmd(t, "", "add", "results.json", "--kind", "tests", "--title", "Tests: 1550 passed, 0 failed"); err == nil ||
		!strings.Contains(err.Error(), "no passed count") {
		t.Fatalf("tests proof without counts = %v, want a refusal", err)
	}
}

// TestProofAddPerf registers a profiler's notes with its measurements:
// Polaris judges each metric and stores the verdict, and refuses a
// measurement with too few runs.
func TestProofAddPerf(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.caller, "perf.md"), "# Launch\nBound by asset decoding.\n")
	measured := `{"base_sha":"9f8e7d6","metrics":[{"name":"cold launch","unit":"ms","better":"lower","runs":7,"threshold_pct":5,` +
		`"base_runs":[98,99,99,100,101,101,102],"head_runs":[118,119,119,120,121,121,122],` +
		`"base":100,"head":120,"base_iqr":[99,101],"head_iqr":[119,121],"base_range":[98,102],"head_range":[118,122]}]}`
	if _, err := runProofCmd(t, measured, "add", "perf.md", "--kind", "perf", "--title", "Launch", "--meta-json", "-"); err != nil {
		t.Fatalf("proof add --kind perf: %v", err)
	}
	items := readTestManifest(t, s.proofDir()).Items
	metrics, _ := items[0].Meta["metrics"].([]any)
	if len(items) != 1 || items[0].Kind != proof.KindPerf || len(metrics) != 1 || metrics[0].(map[string]any)["verdict"] != "regressed" {
		t.Fatalf("items = %+v, want one perf item with a regressed metric", items)
	}
	_, err := runProofCmd(t, strings.Replace(measured, `"runs":7`, `"runs":2`, 1), "add", "perf.md", "--kind", "perf", "--title", "Launch", "--meta-json", "-")
	if err == nil || !strings.Contains(err.Error(), "at least 5") {
		t.Fatalf("perf with 2 runs: %v, want refused", err)
	}
}

func TestProofAddRejectsOversizeVideo(t *testing.T) {
	s := newProofSession(t)
	path := filepath.Join(s.caller, "demo.mp4")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(proof.MaxMediaBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()

	_, err = runProofCmd(t, "", "add", "demo.mp4", "--kind", "video", "--title", "Demo")
	if err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("err = %v, want size error with ffmpeg hint", err)
	}
	if _, statErr := os.Stat(s.proofDir()); !os.IsNotExist(statErr) {
		t.Fatalf("rejected proof created the proof dir: %v", statErr)
	}
}

func TestProofListPrintsManifest(t *testing.T) {
	s := newProofSession(t)
	out, err := runProofCmd(t, "", "list")
	if err != nil {
		t.Fatalf("proof list (empty): %v", err)
	}
	var m proof.Manifest
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if m.OrderID != "order-7" || m.Items == nil || len(m.Items) != 0 {
		t.Fatalf("empty list = %s", out)
	}

	writeTestFile(t, filepath.Join(s.caller, "a.png"), "a")
	if _, err := runProofCmd(t, "", "add", "a.png", "--kind", "screenshot", "--title", "A"); err != nil {
		t.Fatal(err)
	}
	out, err = runProofCmd(t, "", "list", "--order", "order-7")
	if err != nil {
		t.Fatalf("proof list --order: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || len(m.Items) != 1 {
		t.Fatalf("list = %s, %v", out, err)
	}

	t.Setenv("POLARIS_ORDER_ID", "")
	if _, err := runProofCmd(t, "", "list"); !errors.Is(err, errNoSession) {
		t.Fatalf("list without order: err = %v, want errNoSession", err)
	}
}

func TestGitTracksFollowsGitignore(t *testing.T) {
	dir := t.TempDir()
	flow := filepath.Join(dir, ".polaris", "proof", "flows", "flow.txt")
	if gitTracks(context.Background(), dir, flow) {
		t.Fatal("tracked outside a git checkout")
	}
	gitT(t, dir, "init", "-q")
	if !gitTracks(context.Background(), dir, flow) {
		t.Fatal("not tracked with no .gitignore")
	}
	// Aletheia's rule: every dot folder stays out of git.
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/.*/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if gitTracks(context.Background(), dir, flow) {
		t.Fatal("tracked although .gitignore keeps .polaris/ out")
	}
}

func TestProofConfigJSON(t *testing.T) {
	s := newProofSession(t)
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	state := filepath.Join(s.project, ".polaris", "state")
	want := map[string]any{
		"ios":       nil,
		"flows_dir": filepath.Join(s.project, ".polaris", "proof", "flows"),
		// The project here is not a git checkout.
		"flows_tracked": false,
		"state_dir":     state,
		"proof_dir":     s.proofDir(),
		"baseline_dir":  filepath.Join(state, "proof-baseline"),
		"remote":        "origin",
		"base":          "main",
		// No canonical state here, so the order has no recorded base.
		"order_base": nil,
		// Nothing configured and no *screens.json tracked.
		"feature_map": nil,
	}
	for k, v := range want {
		if gv, ok := got[k]; !ok || gv != v {
			t.Errorf("%s = %v (present %v), want %v", k, gv, ok, v)
		}
	}
	if _, ok := got["enforce"]; !ok || len(got) != len(want)+1 {
		t.Errorf("config keys = %v, want exactly %v and enforce", got, want)
	}

	t.Setenv("POLARIS_ORDER_ID", "")
	out, err = runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["proof_dir"] != nil {
		t.Fatalf("proof_dir outside a session = %v, %v; want null", got["proof_dir"], err)
	}
}

// TestProofConfigOrderBase reports the session order's recorded base
// commit, which the audit compares with when given none.
func TestProofConfigOrderBase(t *testing.T) {
	s := newProofSession(t)
	writeOrderBase(t, s.project, "order-7", s.head)
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got struct {
		OrderBase *string `json:"order_base"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.OrderBase == nil || *got.OrderBase != s.head {
		t.Fatalf("order_base = %v, %v; want %s", got.OrderBase, err, s.head)
	}
}

// TestProofConfigEnforceCommands reports the project's [enforce] format
// and lint commands, which the auditor runs over the change.
func TestProofConfigEnforceCommands(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"),
		"[enforce]\nformat = \"swiftformat {files}\"\nlint = \"swiftlint lint --strict {files}\"\nlint_glob = \"*.swift\"\n")
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got struct {
		Enforce struct {
			Format     string `json:"format"`
			Lint       string `json:"lint"`
			FormatGlob string `json:"format_glob"`
			LintGlob   string `json:"lint_glob"`
		} `json:"enforce"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Enforce.Format != "swiftformat {files}" || got.Enforce.Lint != "swiftlint lint --strict {files}" || got.Enforce.LintGlob != "*.swift" {
		t.Fatalf("enforce = %+v, want the configured commands", got.Enforce)
	}
}

func TestProofConfigGitHubRemoteAndBase(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"),
		"[github]\nremote = \"upstream\"\nbase = \"develop\"\n")
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got struct {
		Remote string `json:"remote"`
		Base   string `json:"base"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Remote != "upstream" || got.Base != "develop" {
		t.Fatalf("remote, base = %q, %q; want upstream, develop", got.Remote, got.Base)
	}

	out, err = runProofCmd(t, "", "config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "remote:       upstream\n") || !strings.Contains(out, "base:         develop\n") {
		t.Fatalf("text output lacks remote and base:\n%s", out)
	}
}

func TestProofConfigInvalidIOS(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"),
		"[proof.ios]\nworkspace = \"App.xcworkspace\"\n")
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config with invalid [proof.ios]: %v, want it to still run", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if v, ok := got["ios"]; !ok || v != nil {
		t.Fatalf("ios = %v (present %v), want null", v, ok)
	}

	out, err = runProofCmd(t, "", "config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ios:          (invalid: scheme is required") {
		t.Fatalf("text output does not surface the [proof.ios] problem:\n%s", out)
	}
}

func TestProofConfigJSONIOS(t *testing.T) {
	s := newProofSession(t)
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"),
		"[proof.ios]\nworkspace = \"App.xcworkspace\"\nscheme = \"App\"\n")
	out, err := runProofCmd(t, "", "config", "--json")
	if err != nil {
		t.Fatalf("proof config: %v", err)
	}
	var got struct {
		IOS map[string]any `json:"ios"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	want := map[string]any{
		"workspace":        "App.xcworkspace",
		"project":          "",
		"scheme":           "App",
		"bundle_id":        "",
		"golden_simulator": "Golden",
		"signing":          "adhoc",
		"simulators":       float64(2),
	}
	if len(got.IOS) != len(want) {
		t.Fatalf("ios = %v, want exactly %v", got.IOS, want)
	}
	for k, v := range want {
		if got.IOS[k] != v {
			t.Errorf("ios.%s = %v, want %v", k, got.IOS[k], v)
		}
	}
}
