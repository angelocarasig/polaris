package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// legacyProject returns a git repo holding only a legacy .polaris.toml, and
// restores the working directory afterwards (PersistentPreRunE chdirs).
func legacyProject(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, ".polaris.toml"), []byte("mode = \"supervised\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func executeRoot(t *testing.T, dir string, args ...string) error {
	t.Helper()
	root := NewRootCmd(Build{})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"--project-dir", dir}, args...))
	return root.Execute()
}

func TestLegacyLayoutGatedCommandsError(t *testing.T) {
	cases := [][]string{
		{"start", "--once"},
		{"status"},
		{"reset"},
		{"event", "emit", "stage_message"},
		{"skills", "list"},
		{"skills", "install"},
		{"proof", "list"},
	}
	for _, args := range cases {
		t.Run(args[0], func(t *testing.T) {
			dir := legacyProject(t)
			err := executeRoot(t, dir, args...)
			if !errors.Is(err, errLegacyLayout) {
				t.Fatalf("%v: err = %v, want errLegacyLayout", args, err)
			}
			if _, statErr := os.Stat(filepath.Join(dir, ".polaris", "config.toml")); statErr == nil {
				t.Fatalf("%v scaffolded .polaris/config.toml on a legacy project", args)
			}
		})
	}
}

func TestLegacyLayoutExemptCommandsRun(t *testing.T) {
	cases := [][]string{
		{"version"},
		{"schema", "list"},
		{"worktree", "list"},
		{"migrate"},
	}
	for _, args := range cases {
		t.Run(args[0], func(t *testing.T) {
			dir := legacyProject(t)
			if err := executeRoot(t, dir, args...); err != nil {
				t.Fatalf("%v on legacy project: %v", args, err)
			}
		})
	}
}

func TestCheckLegacyLayout(t *testing.T) {
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name      string
		legacy    bool
		newConfig bool
		wantErr   bool
	}{
		{"fresh project", false, false, false},
		{"legacy only", true, false, true},
		{"migrated", false, true, false},
		{"both present", true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.legacy {
				write(t, filepath.Join(dir, ".polaris.toml"))
			}
			if tc.newConfig {
				write(t, filepath.Join(dir, ".polaris", "config.toml"))
			}
			err := checkLegacyLayout("start", dir)
			if gotErr := errors.Is(err, errLegacyLayout); gotErr != tc.wantErr {
				t.Fatalf("checkLegacyLayout = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestRootCommandRegistersAllSubcommands(t *testing.T) {
	root := NewRootCmd(Build{})

	expected := []string{
		"start", "version", "skills", "schema", "status",
		"worktree", "event", "reset", "migrate", "proof",
	}

	found := map[string]bool{}
	for _, cmd := range root.Commands() {
		found[cmd.Name()] = true
	}

	for _, name := range expected {
		if !found[name] {
			t.Fatalf("%q command not registered", name)
		}
	}
}

func TestWorktreeCommandRegistersSubcommands(t *testing.T) {
	root := NewRootCmd(Build{})
	var wt *cobra.Command
	for _, cmd := range root.Commands() {
		if cmd.Name() == "worktree" {
			wt = cmd
			break
		}
	}
	if wt == nil {
		t.Fatal("worktree command not registered")
	}

	expected := map[string]bool{
		"hook": true, "create": true, "merge": true,
		"cleanup": true, "list": true, "prune": true,
	}
	for _, cmd := range wt.Commands() {
		delete(expected, cmd.Name())
	}
	for name := range expected {
		t.Fatalf("worktree %q subcommand not registered", name)
	}
}

func TestProjectDirFlagRegistered(t *testing.T) {
	root := NewRootCmd(Build{})
	f := root.PersistentFlags().Lookup("project-dir")
	if f == nil {
		t.Fatal("--project-dir flag not registered")
	}
	if f.DefValue != "" {
		t.Fatalf("--project-dir default = %q, want empty", f.DefValue)
	}
}

func TestResolveProjectDirDefaultsToCwd(t *testing.T) {
	t.Setenv("POLARIS_PROJECT_DIR", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveProjectDir("")
	if err != nil {
		t.Fatal(err)
	}
	if got != cwd {
		t.Fatalf("resolveProjectDir(\"\") = %q, want %q", got, cwd)
	}
}

func TestResolveProjectDirFromFlag(t *testing.T) {
	dir := t.TempDir()
	got, err := resolveProjectDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	// TempDir may return a symlinked path on macOS; compare via EvalSymlinks.
	wantAbs, _ := filepath.EvalSymlinks(dir)
	gotAbs, _ := filepath.EvalSymlinks(got)
	if gotAbs != wantAbs {
		t.Fatalf("resolveProjectDir(%q) = %q, want %q", dir, got, wantAbs)
	}
}

func TestResolveProjectDirFromEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("POLARIS_PROJECT_DIR", dir)
	got, err := resolveProjectDir("")
	if err != nil {
		t.Fatal(err)
	}
	wantAbs, _ := filepath.EvalSymlinks(dir)
	gotAbs, _ := filepath.EvalSymlinks(got)
	if gotAbs != wantAbs {
		t.Fatalf("resolveProjectDir(\"\") with env = %q, want %q", got, wantAbs)
	}
}

func TestResolveProjectDirFlagBeatsEnv(t *testing.T) {
	flagDir := t.TempDir()
	envDir := t.TempDir()
	t.Setenv("POLARIS_PROJECT_DIR", envDir)
	got, err := resolveProjectDir(flagDir)
	if err != nil {
		t.Fatal(err)
	}
	wantAbs, _ := filepath.EvalSymlinks(flagDir)
	gotAbs, _ := filepath.EvalSymlinks(got)
	if gotAbs != wantAbs {
		t.Fatalf("flag should beat env: got %q, want %q", got, wantAbs)
	}
}

// An agent session runs in a worktree with POLARIS_PROJECT_DIR pointing at
// the main checkout: its polaris calls must reach the main project's state,
// and CallerWD must keep the worktree for relative file arguments.
func TestRootEnvProjectDirFromWorktree(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	projectDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projectDir, ".polaris"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, ".polaris", "config.toml"), []byte("mode = \"supervised\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeDir := filepath.Join(projectDir, ".polaris", "worktrees", "order-1")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(worktreeDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLARIS_PROJECT_DIR", projectDir)

	app := &App{}
	root := newRootCmd(app)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	var runtimeDir string
	root.AddCommand(&cobra.Command{
		Use: "probe",
		RunE: func(*cobra.Command, []string) error {
			var err error
			runtimeDir, err = app.RuntimeDir()
			return err
		},
	})
	root.SetArgs([]string{"probe"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute probe: %v", err)
	}

	if want := filepath.Join(projectDir, ".polaris", "state"); runtimeDir != want {
		t.Fatalf("RuntimeDir() = %q, want %q", runtimeDir, want)
	}
	if app.CallerWD != worktreeDir {
		t.Fatalf("CallerWD = %q, want %q", app.CallerWD, worktreeDir)
	}
}

func TestResolveProjectDirRejectsNonexistent(t *testing.T) {
	_, err := resolveProjectDir("/no/such/path/for/polaris")
	if err == nil {
		t.Fatal("expected error for nonexistent path")
	}
}

func TestResolveProjectDirRejectsFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "not-a-dir")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	_, err = resolveProjectDir(f.Name())
	if err == nil {
		t.Fatal("expected error for file path")
	}
}

func TestSkillsCommandRegistersSubcommands(t *testing.T) {
	root := NewRootCmd(Build{})
	var sk *cobra.Command
	for _, cmd := range root.Commands() {
		if cmd.Name() == "skills" {
			sk = cmd
			break
		}
	}
	if sk == nil {
		t.Fatal("skills command not registered")
	}

	expected := map[string]bool{"list": true, "install": true}
	for _, cmd := range sk.Commands() {
		delete(expected, cmd.Name())
	}
	for name := range expected {
		t.Fatalf("skills %q subcommand not registered", name)
	}
}
