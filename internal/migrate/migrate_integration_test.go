package migrate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/worktree"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// legacyRepo builds a committed git repo on the legacy layout, with a linked
// worktree at .worktrees/x.
func legacyRepo(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping git integration test in -short mode")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.email", "test@test.com")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "gc.auto", "0")
	t.Cleanup(func() { _ = exec.Command("git", "-C", dir, "worktree", "prune", "--expire", "now").Run() })

	write(t, filepath.Join(dir, ".polaris.toml"), "mode = \"supervised\"\n\n[skills]\npaths = [\".agents/skills\", \"~/.polaris/skills\"]\n")
	write(t, filepath.Join(dir, ".gitignore"), "bin/\n.polaris/*\n# Git worktrees\n.worktrees/\n# Obsidian\nbrain/.obsidian/\n")
	write(t, filepath.Join(dir, ".agents", "skills", "demo", "SKILL.md"), "---\nname: demo\n---\nSee brain/todos.md.\n")
	write(t, filepath.Join(dir, ".agents", "hooks", "pre.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(dir, "brain", "todos.md"), "- [ ] one\n")
	write(t, filepath.Join(dir, "brain", "notes.md"), "notes\n")
	write(t, filepath.Join(dir, "README.md"), "readme\n")
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"skills": "../.agents/skills", "hooks": "../.agents/hooks", "agents": "../.agents/agents"} {
		if err := os.Symlink(target, filepath.Join(dir, ".claude", name)); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "legacy layout")

	// Untracked runtime state, ignored by the legacy .polaris/* rule.
	write(t, filepath.Join(dir, ".polaris", "mise.json"), "{}\n")
	write(t, filepath.Join(dir, ".polaris", "sessions", "s1", "events.ndjson"), "{}\n")
	write(t, filepath.Join(dir, ".polaris", "polaris.lock"), "1\n")
	write(t, filepath.Join(dir, ".worktrees", ".merge-lock"), "999999999\n0")
	write(t, filepath.Join(dir, "brain", ".obsidian", "app.json"), "{}\n")

	runGit(t, dir, "worktree", "add", "-q", ".worktrees/x", "-b", "x")
	return dir
}

func planFor(t *testing.T, root string) Result {
	t.Helper()
	scan, err := ScanProject(root)
	if err != nil {
		t.Fatalf("ScanProject: %v", err)
	}
	res, err := Plan(scan)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return res
}

func TestMigrateLegacyRepoEndToEnd(t *testing.T) {
	dir := legacyRepo(t)
	mover := &worktree.App{Root: dir, Quiet: true}

	for run := 1; run <= 2; run++ {
		res := planFor(t, dir)
		if run == 1 && len(res.Steps) == 0 {
			t.Fatal("first plan is empty on a legacy repo")
		}
		if run == 2 && len(res.Steps) != 0 {
			t.Fatalf("second plan is not empty:\n%s", strings.Join(render(res.Steps), "\n"))
		}
		if err := Apply(dir, res.Steps, mover, nil); err != nil {
			t.Fatalf("Apply run %d: %v", run, err)
		}
	}

	if list := runGit(t, dir, "worktree", "list", "--porcelain"); strings.Contains(list, "prunable") {
		t.Fatalf("worktree list has prunable entries:\n%s", list)
	}
	if !worktree.IsRealWorktree(filepath.Join(dir, ".polaris", "worktrees", "x")) {
		t.Fatal(".polaris/worktrees/x is not a worktree")
	}
	if got := strings.TrimSpace(runGit(t, filepath.Join(dir, ".polaris", "worktrees", "x"), "branch", "--show-current")); got != "x" {
		t.Fatalf("moved worktree branch = %q, want x", got)
	}

	// .polaris/config.toml must be trackable; state and worktrees must not.
	if err := exec.Command("git", "-C", dir, "check-ignore", "-q", ".polaris/config.toml").Run(); err == nil {
		t.Fatal(".polaris/config.toml is ignored by git")
	}
	for _, ignored := range []string{".polaris/state/mise.json", ".polaris/worktrees/x", ".polaris/brain/.obsidian/app.json"} {
		if err := exec.Command("git", "-C", dir, "check-ignore", "-q", ignored).Run(); err != nil {
			t.Errorf("%s is not ignored by git", ignored)
		}
	}

	config, err := os.ReadFile(filepath.Join(dir, ".polaris", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `".polaris/skills"`) || strings.Contains(string(config), ".agents") {
		t.Fatalf("config not rewritten:\n%s", config)
	}

	for _, gone := range []string{".polaris.toml", ".agents", "brain", ".worktrees", ".claude/agents", ".polaris/mise.json"} {
		if exists(filepath.Join(dir, gone)) {
			t.Errorf("%s still exists", gone)
		}
	}
	for _, present := range []string{
		".polaris/state/mise.json", ".polaris/state/sessions/s1/events.ndjson", ".polaris/state/polaris.lock",
		".polaris/skills/demo/SKILL.md", ".polaris/hooks/pre.sh",
		".polaris/todos.md", ".polaris/brain/notes.md", ".claude/skills/demo/SKILL.md", ".claude/hooks/pre.sh",
	} {
		if !exists(filepath.Join(dir, present)) {
			t.Errorf("%s missing", present)
		}
	}
	if exists(filepath.Join(dir, ".polaris", "brain", "todos.md")) {
		t.Error("brain/todos.md moved with brain/ instead of to .polaris/todos.md")
	}

	rootIgnore, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(rootIgnore) != "bin/\n" {
		t.Fatalf("root .gitignore = %q, want only bin/", rootIgnore)
	}
}

func TestMigrateResumesAfterConfigWrite(t *testing.T) {
	dir := legacyRepo(t)
	mover := &worktree.App{Root: dir, Quiet: true}

	first := planFor(t, dir)
	if s := first.Steps[0]; s.Kind != KindWrite || s.To != ".polaris/config.toml" {
		t.Fatalf("first step = %s, want the config write", s)
	}
	// Simulate a crash right after the config write.
	if err := Apply(dir, first.Steps[:1], mover, nil); err != nil {
		t.Fatalf("Apply config write: %v", err)
	}

	resumed := planFor(t, dir)
	if s := resumed.Steps[0]; s.Kind != KindDelete || s.From != ".polaris.toml" {
		t.Fatalf("resumed first step = %s, want delete .polaris.toml", s)
	}
	if err := Apply(dir, resumed.Steps, mover, nil); err != nil {
		t.Fatalf("Apply resumed plan: %v", err)
	}
	if again := planFor(t, dir); len(again.Steps) != 0 {
		t.Fatalf("plan after resume is not empty:\n%s", strings.Join(render(again.Steps), "\n"))
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMigrateMergesDuplicateRuntimeDirs(t *testing.T) {
	dir := legacyRepo(t)
	mover := &worktree.App{Root: dir, Quiet: true}
	legacy := filepath.Join(dir, ".polaris", "sessions")
	state := filepath.Join(dir, ".polaris", "state", "sessions")
	// legacyRepo already has .polaris/sessions/s1/events.ndjson.
	write(t, filepath.Join(legacy, "s0", "events.ndjson"), "legacy s0\n")
	write(t, filepath.Join(legacy, "s2", "events.ndjson"), "legacy s2 events\n")
	write(t, filepath.Join(legacy, "s2", "notes.md"), "legacy s2 notes\n")
	write(t, filepath.Join(state, "s2", "events.ndjson"), "state s2 events\n")
	write(t, filepath.Join(state, "s3", "events.ndjson"), "state s3\n")

	res := planFor(t, dir)
	if err := Apply(dir, res.Steps, mover, nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if again := planFor(t, dir); len(again.Steps) != 0 {
		t.Fatalf("second plan is not empty:\n%s", strings.Join(render(again.Steps), "\n"))
	}

	if exists(legacy) {
		t.Error(".polaris/sessions still exists after the merge")
	}
	for rel, want := range map[string]string{
		"s0/events.ndjson": "legacy s0\n",       // legacy only: moved
		"s1/events.ndjson": "{}\n",              // legacy only: moved
		"s2/events.ndjson": "state s2 events\n", // both: state copy kept
		"s2/notes.md":      "legacy s2 notes\n", // legacy only inside a shared session: moved
		"s3/events.ndjson": "state s3\n",        // state only: untouched
	} {
		if got := readFile(t, filepath.Join(state, filepath.FromSlash(rel))); got != want {
			t.Errorf("state/sessions/%s = %q, want %q", rel, got, want)
		}
	}
	var deleted []string
	for _, s := range res.Steps {
		if s.Kind == KindDelete && strings.HasPrefix(s.From, ".polaris/sessions/") {
			deleted = append(deleted, s.From)
		}
	}
	if strings.Join(deleted, ",") != ".polaris/sessions/s2/events.ndjson" {
		t.Errorf("deleted legacy session files = %v, want only s2/events.ndjson", deleted)
	}
}

func TestScanProjectRefusesHeldLock(t *testing.T) {
	dir := legacyRepo(t)
	lock, err := lockfile.TryLock(filepath.Join(dir, ".polaris", "polaris.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	scan, err := ScanProject(dir)
	if err != nil {
		t.Fatalf("ScanProject: %v", err)
	}
	if _, err := Plan(scan); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Plan err = %v, want ErrLockHeld", err)
	}
}

func TestLockInstanceRefusesHeldLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, filepath.FromSlash(InstanceLockRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	other, err := lockfile.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockInstance(dir); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("LockInstance err = %v, want ErrLockHeld", err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	mine, err := LockInstance(dir)
	if err != nil {
		t.Fatalf("LockInstance after release: %v", err)
	}
	defer mine.Close()
	if held, err := lockfile.IsHeld(path); err != nil || !held {
		t.Fatalf("IsHeld = %v, %v while LockInstance holds it, want true", held, err)
	}
}

func TestLockInstanceCreatesStateDir(t *testing.T) {
	dir := t.TempDir()
	lock, err := LockInstance(dir)
	if err != nil {
		t.Fatalf("LockInstance: %v", err)
	}
	defer lock.Close()
	if !exists(filepath.Join(dir, filepath.FromSlash(InstanceLockRel))) {
		t.Fatalf("%s not created", InstanceLockRel)
	}
}

func TestScanProjectLockedIgnoresOwnLock(t *testing.T) {
	dir := legacyRepo(t)
	lock, err := LockInstance(dir)
	if err != nil {
		t.Fatalf("LockInstance: %v", err)
	}
	defer lock.Close()

	scan, err := ScanProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(scan.HeldLocks, InstanceLockRel) {
		t.Fatalf("ScanProject HeldLocks = %v, want %s", scan.HeldLocks, InstanceLockRel)
	}
	locked, err := ScanProjectLocked(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(locked.HeldLocks) != 0 {
		t.Fatalf("ScanProjectLocked HeldLocks = %v, want none", locked.HeldLocks)
	}
	res, err := Plan(locked)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// The lock file now exists in state/, so the legacy copy is deleted
	// rather than moved over it.
	var found bool
	for _, s := range res.Steps {
		if s.From == ".polaris/polaris.lock" {
			found = s.Kind == KindDelete
		}
	}
	if !found {
		t.Fatalf("plan does not delete the legacy .polaris/polaris.lock:\n%s", strings.Join(render(res.Steps), "\n"))
	}
}

func TestScanProjectRefusesLiveMergeLock(t *testing.T) {
	dir := legacyRepo(t)
	write(t, filepath.Join(dir, ".worktrees", ".merge-lock"), strconv.Itoa(os.Getpid())+"\n0")

	scan, err := ScanProject(dir)
	if err != nil {
		t.Fatalf("ScanProject: %v", err)
	}
	if _, err := Plan(scan); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Plan err = %v, want ErrLockHeld", err)
	}
}

func TestScanProjectRefusesLinkedWorktree(t *testing.T) {
	dir := legacyRepo(t)
	scan, err := ScanProject(filepath.Join(dir, ".worktrees", "x"))
	if err != nil {
		t.Fatalf("ScanProject: %v", err)
	}
	if _, err := Plan(scan); !errors.Is(err, ErrLinkedWorktree) {
		t.Fatalf("Plan err = %v, want ErrLinkedWorktree", err)
	}
}

func TestScanProjectChangesNothing(t *testing.T) {
	dir := legacyRepo(t)
	before := runGit(t, dir, "status", "--porcelain", "--ignored")
	if res := planFor(t, dir); len(res.Steps) == 0 {
		t.Fatal("plan is empty on a legacy repo")
	}
	if exists(filepath.Join(dir, ".polaris", "state")) {
		t.Fatal("scanning created .polaris/state")
	}
	if after := runGit(t, dir, "status", "--porcelain", "--ignored"); after != before {
		t.Fatalf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".polaris", "polaris.lock")); string(data) != "1\n" {
		t.Fatalf("scanning rewrote .polaris/polaris.lock: %q", data)
	}
	if exists(filepath.Join(dir, ".polaris", "state", "polaris.lock")) {
		t.Fatal("scanning created .polaris/state/polaris.lock")
	}
}
