package paths

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNewDerivesEveryPath(t *testing.T) {
	root := t.TempDir()
	l := New(root)

	want := map[string]string{
		"Root":          filepath.Join(root, ".polaris"),
		"Config":        filepath.Join(root, ".polaris", "config.toml"),
		"GitignoreFile": filepath.Join(root, ".polaris", ".gitignore"),
		"State":         filepath.Join(root, ".polaris", "state"),
		"Worktrees":     filepath.Join(root, ".polaris", "worktrees"),
		"Skills":        filepath.Join(root, ".polaris", "skills"),
		"Hooks":         filepath.Join(root, ".polaris", "hooks"),
		"Brain":         filepath.Join(root, ".polaris", "brain"),
		"Todos":         filepath.Join(root, ".polaris", "todos.md"),
		"ProofFlows":    filepath.Join(root, ".polaris", "proof", "flows"),
		"MergeLock":     filepath.Join(root, ".polaris", "state", ".merge-lock"),
		"LegacyConfig":  filepath.Join(root, ".polaris.toml"),
	}
	got := map[string]string{
		"Root":          l.Root,
		"Config":        l.Config,
		"GitignoreFile": l.GitignoreFile,
		"State":         l.State,
		"Worktrees":     l.Worktrees,
		"Skills":        l.Skills,
		"Hooks":         l.Hooks,
		"Brain":         l.Brain,
		"Todos":         l.Todos,
		"ProofFlows":    l.ProofFlows,
		"MergeLock":     l.MergeLock,
		"LegacyConfig":  l.LegacyConfig,
	}
	for field, w := range want {
		if got[field] != w {
			t.Errorf("%s = %q, want %q", field, got[field], w)
		}
	}
}

func TestNewMakesRelativeRootAbsoluteAndClean(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	l := New("./sub/../proj/")
	if want := filepath.Join(wd, "proj", ".polaris"); l.Root != want {
		t.Fatalf("Root = %q, want %q", l.Root, want)
	}
}

func TestNewPerformsNoFileIO(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	_ = New(root)
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("New created or touched %q: stat err = %v", root, err)
	}
}

func TestRelativeConstantsMatchLayout(t *testing.T) {
	root := t.TempDir()
	l := New(root)
	if got := filepath.Join(root, ConfigRel); got != l.Config {
		t.Errorf("ConfigRel joins to %q, want %q", got, l.Config)
	}
	if got := filepath.Join(root, SkillsRel); got != l.Skills {
		t.Errorf("SkillsRel joins to %q, want %q", got, l.Skills)
	}
}

func TestProofState(t *testing.T) {
	l := New(t.TempDir())

	got, err := l.ProofState("order-42")
	if err != nil {
		t.Fatalf("ProofState(order-42): %v", err)
	}
	if want := filepath.Join(l.State, "proof", "order-42"); got != want {
		t.Fatalf("ProofState = %q, want %q", got, want)
	}

	for _, bad := range []string{"", "a/b", "..", ".", `a\b`, "../x", "/abs"} {
		t.Run(bad, func(t *testing.T) {
			p, err := l.ProofState(bad)
			if !errors.Is(err, ErrInvalidOrderID) {
				t.Fatalf("ProofState(%q) = %q, %v; want ErrInvalidOrderID", bad, p, err)
			}
			if p != "" {
				t.Fatalf("ProofState(%q) returned path %q on error", bad, p)
			}
		})
	}
}

func TestInWorktrees(t *testing.T) {
	root := t.TempDir()
	l := New(root)
	existing := filepath.Join(l.Worktrees, "order-1")
	if err := os.MkdirAll(filepath.Join(existing, "src"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		want bool
	}{
		{"existing worktree", existing, true},
		{"nested in worktree", filepath.Join(existing, "src"), true},
		{"not yet created worktree", filepath.Join(l.Worktrees, "order-2"), true},
		{"worktrees dir itself", l.Worktrees, false},
		{"sibling with shared prefix", l.Worktrees + "-other", false},
		{"state dir", l.State, false},
		{"project root", root, false},
		{"escapes via dotdot", filepath.Join(l.Worktrees, "..", "state"), false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := l.InWorktrees(tc.path); got != tc.want {
				t.Fatalf("InWorktrees(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestInWorktreesResolvesSymlinksOnBothSides(t *testing.T) {
	realDir := t.TempDir()
	resolvedReal, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	viaReal := New(realDir)
	viaResolved := New(resolvedReal)
	viaLink := New(link)
	const wt = "order-1"
	if err := os.MkdirAll(filepath.Join(viaReal.Worktrees, wt), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		layout Layout
		path   string
		want   bool
	}{
		{"link layout, real path", viaLink, filepath.Join(viaReal.Worktrees, wt), true},
		{"real layout, link path", viaReal, filepath.Join(viaLink.Worktrees, wt), true},
		{"resolved layout, tempdir path", viaResolved, filepath.Join(viaReal.Worktrees, wt), true},
		{"tempdir layout, resolved path", viaReal, filepath.Join(viaResolved.Worktrees, wt), true},
		{"link layout, missing path under real", viaLink, filepath.Join(viaReal.Worktrees, "order-9"), true},
		{"link layout, outside", viaLink, viaReal.State, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.layout.InWorktrees(tc.path); got != tc.want {
				t.Fatalf("InWorktrees(%q) with Worktrees=%q = %v, want %v",
					tc.path, tc.layout.Worktrees, got, tc.want)
			}
		})
	}
}
