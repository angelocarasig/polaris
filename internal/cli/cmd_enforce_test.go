package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

// enforceSession is a project with its config and an order worktree that is
// its own git repository, as an agent session sees them.
type enforceSession struct {
	project, worktree string
}

func newEnforceSession(t *testing.T, config string) enforceSession {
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
	s := enforceSession{project: filepath.Join(base, "project"), worktree: filepath.Join(base, "wt")}
	writeTestFile(t, filepath.Join(s.project, ".polaris", "config.toml"), config)
	writeTestFile(t, filepath.Join(s.worktree, "App", "Reader.swift"), "queue.asyncAfter(deadline: x) {}\n")
	gitT(t, s.worktree, "init", "-q")
	gitT(t, s.worktree, "add", ".")
	gitT(t, s.worktree, "commit", "-q", "-m", "base")
	if err := os.Chdir(s.worktree); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLARIS_PROJECT_DIR", s.project)
	t.Setenv("POLARIS_WORKTREE", s.worktree)
	t.Setenv("POLARIS_ORDER_ID", "")
	t.Setenv("POLARIS_ALLOW_MD", "")
	return s
}

func runEnforceCmd(t *testing.T, stdin string, args ...string) (string, error) {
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
	root.SetArgs(append([]string{"enforce"}, args...))
	err = root.Execute()
	return out.String(), err
}

func toolInput(t *testing.T, cwd, tool, filePath string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"cwd": cwd, "tool_name": tool, "tool_input": map[string]any{"file_path": filePath}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEnforceHookReadsProjectConfig(t *testing.T) {
	for _, tt := range []struct {
		config string
		denied bool
	}{
		{"mode = \"auto\"\n", true},
		{"[enforce]\nallow_markdown = true\n", false},
	} {
		s := newEnforceSession(t, tt.config)
		out, err := runEnforceCmd(t, toolInput(t, s.worktree, "Write", filepath.Join(s.worktree, "NOTES.md")), "hook", "pre-tool-use")
		if err != nil {
			t.Fatalf("hook: %v", err)
		}
		if got := strings.Contains(out, `"permissionDecision":"deny"`); got != tt.denied {
			t.Fatalf("config %q: output %q, denied = %v, want %v", tt.config, out, got, tt.denied)
		}
	}
}

// The lint command runs in the session's working directory, the order
// worktree, not in the project directory polaris changes into.
func TestEnforceHookLintsInTheSessionDirectory(t *testing.T) {
	s := newEnforceSession(t, "[enforce]\nlint = \"test -f App/Reader.swift || { echo 'not in the worktree'; exit 1; }\"\n")
	out, err := runEnforceCmd(t, toolInput(t, s.worktree, "Edit", filepath.Join(s.worktree, "App", "Reader.swift")), "hook", "post-tool-use")
	if err != nil {
		t.Fatalf("hook: %v", err)
	}
	if out != "" {
		t.Fatalf("output = %q, want none", out)
	}
}

func writeOrderBase(t *testing.T, project, orderID, baseSHA string) {
	t.Helper()
	st := state.State{
		Orders: map[string]state.OrderNode{orderID: {
			OrderID:  orderID,
			Status:   state.OrderActive,
			Delivery: &state.OrderDeliveryNode{Branch: "polaris/" + orderID, BaseSHA: baseSHA, HeadSHA: baseSHA},
		}},
		Mode:          state.RunModeAuto,
		SchemaVersion: statever.Current,
		LastEventID:   "1",
	}
	path := filepath.Join(project, ".polaris", "state", "state.snapshot.json")
	if err := reducer.WriteSnapshotAtomic(path, reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
}

func TestEnforceRatchetAgainstTheOrderBase(t *testing.T) {
	s := newEnforceSession(t, "mode = \"auto\"\n")
	writeOrderBase(t, s.project, "ALE-9", gitT(t, s.worktree, "rev-parse", "HEAD"))
	t.Setenv("POLARIS_ORDER_ID", "ALE-9")

	out, err := runEnforceCmd(t, "", "ratchet")
	if err != nil {
		t.Fatalf("ratchet at base: %v\n%s", err, out)
	}
	if !strings.Contains(out, "asyncAfter: 1 -> 1") {
		t.Fatalf("output = %q, want the seed pattern counted", out)
	}
	if _, err := os.Stat(filepath.Join(s.project, ".polaris", "state", "ratchet.json")); err != nil {
		t.Fatalf("baseline not written to the project state: %v", err)
	}

	writeTestFile(t, filepath.Join(s.worktree, "App", "Reader.swift"), "queue.asyncAfter(deadline: x) {}\nqueue.asyncAfter(deadline: y) {}\n")
	out, err = runEnforceCmd(t, "", "ratchet")
	if err == nil || !strings.Contains(err.Error(), "1 pattern rose") {
		t.Fatalf("err = %v, want the rise reported\n%s", err, out)
	}
	if !strings.Contains(out, "App/Reader.swift:2") {
		t.Fatalf("output = %q, want the new occurrence", out)
	}
}

// TestEnforceCommitsAgainstTheOrderBase lists the order's commits that
// break the one-line format or mention AI, and passes when there are none.
func TestEnforceCommitsAgainstTheOrderBase(t *testing.T) {
	s := newEnforceSession(t, "mode = \"auto\"\n")
	writeOrderBase(t, s.project, "ALE-9", gitT(t, s.worktree, "rev-parse", "HEAD"))
	t.Setenv("POLARIS_ORDER_ID", "ALE-9")

	gitT(t, s.worktree, "commit", "-q", "--allow-empty", "-m", "feat: add pinch zoom")
	if out, err := runEnforceCmd(t, "", "commits"); err != nil {
		t.Fatalf("commits with a good message: %v\n%s", err, out)
	}
	gitT(t, s.worktree, "commit", "-q", "--allow-empty", "-m", "Fix: Zoom.")
	bad := gitT(t, s.worktree, "rev-parse", "--short", "HEAD")
	out, err := runEnforceCmd(t, "", "commits")
	if err == nil || !strings.Contains(err.Error(), "1 commit") || !strings.Contains(out, bad) || !strings.Contains(out, "not in the form") {
		t.Fatalf("commits = %q, %v; want %s listed and a failure", out, err, bad)
	}
}

func TestEnforceRatchetWithoutBase(t *testing.T) {
	newEnforceSession(t, "mode = \"auto\"\n")
	_, err := runEnforceCmd(t, "", "ratchet")
	if err == nil || !strings.Contains(err.Error(), "base commit not set") {
		t.Fatalf("err = %v, want base commit not set", err)
	}
}
