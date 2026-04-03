package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/procx"
)

// existsPaths are the fixed paths whose existence Plan checks.
var existsPaths = []string{
	"todos.md", "brain", "brain/todos.md", ".worktrees",
	".polaris/skills", ".polaris/hooks", ".polaris/todos.md", ".polaris/brain",
}

// referencedOldPaths are the old paths searched for in tracked file contents.
var referencedOldPaths = []string{".agents/", ".polaris.toml", ".worktrees/", "brain/"}

// ScanProject reads the project at root into a Scan. It changes nothing on
// disk.
func ScanProject(root string) (Scan, error) {
	sc := Scan{Exists: map[string]bool{}, ClaudeLinks: map[string]Link{}}
	abs := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

	linked, err := isLinkedWorktree(root)
	if err != nil {
		return Scan{}, err
	}
	sc.LinkedWorktree = linked

	if sc.HeldLocks, err = heldLocks(root); err != nil {
		return Scan{}, err
	}

	if sc.LegacyConfig, err = readOptional(abs(".polaris.toml")); err != nil {
		return Scan{}, err
	}
	if sc.Config, err = readOptional(abs(paths.ConfigRel)); err != nil {
		return Scan{}, err
	}
	if sc.RootGitignore, err = readOptional(abs(".gitignore")); err != nil {
		return Scan{}, err
	}
	if sc.PolarisGitignore, err = readOptional(abs(".polaris/.gitignore")); err != nil {
		return Scan{}, err
	}

	var polaris []string
	if polaris, err = listDir(abs(".polaris")); err != nil {
		return Scan{}, err
	}
	sc.PolarisDir = polaris != nil
	sc.PolarisEntries = polaris
	if sc.StateEntries, err = listDir(abs(".polaris/state")); err != nil {
		return Scan{}, err
	}
	if sc.RuntimeOverlaps, err = runtimeOverlaps(root, sc.PolarisEntries, sc.StateEntries); err != nil {
		return Scan{}, err
	}
	if sc.AgentsEntries, err = listDir(abs(".agents")); err != nil {
		return Scan{}, err
	}

	for _, rel := range existsPaths {
		if _, err := os.Lstat(abs(rel)); err == nil {
			sc.Exists[rel] = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Scan{}, fmt.Errorf("stat %s: %w", rel, err)
		}
	}

	for _, name := range []string{"skills", "hooks", "agents"} {
		link, ok, err := readLink(abs(".claude/" + name))
		if err != nil {
			return Scan{}, err
		}
		if ok {
			sc.ClaudeLinks[name] = link
		}
	}

	if sc.Worktrees, sc.Prunable, err = scanWorktrees(root); err != nil {
		return Scan{}, err
	}
	if sc.References, err = findReferences(root); err != nil {
		return Scan{}, err
	}
	return sc, nil
}

// readOptional returns a file's contents, or nil when it does not exist.
func readOptional(path string) (*string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	s := string(data)
	return &s, nil
}

// listDir returns the sorted entry names of dir: nil when dir does not exist,
// and a non-nil empty slice when it is empty.
func listDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// runtimeOverlaps compares each runtime entry present in both .polaris/ and
// .polaris/state/ with its state counterpart.
func runtimeOverlaps(root string, polaris, state []string) (map[string]Overlap, error) {
	var out map[string]Overlap
	for _, name := range polaris {
		if keptPolarisEntries[name] || !contains(state, name) {
			continue
		}
		o, err := overlap(filepath.Join(root, ".polaris", name), filepath.Join(root, ".polaris", "state", name))
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]Overlap{}
		}
		out[name] = o
	}
	return out, nil
}

// overlap compares legacy with state, both of which exist, descending only
// where both are directories.
func overlap(legacy, state string) (Overlap, error) {
	li, err := os.Lstat(legacy)
	if err != nil {
		return Overlap{}, fmt.Errorf("stat %s: %w", legacy, err)
	}
	si, err := os.Lstat(state)
	if err != nil {
		return Overlap{}, fmt.Errorf("stat %s: %w", state, err)
	}
	o := Overlap{LegacyDir: li.IsDir(), StateDir: si.IsDir()}
	if !o.LegacyDir || !o.StateDir {
		return o, nil
	}
	names, err := listDir(legacy)
	if err != nil {
		return Overlap{}, err
	}
	o.Children = make(map[string]*Overlap, len(names))
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(state, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			o.Children[name] = nil
		case err != nil:
			return Overlap{}, fmt.Errorf("stat %s: %w", filepath.Join(state, name), err)
		default:
			child, err := overlap(filepath.Join(legacy, name), filepath.Join(state, name))
			if err != nil {
				return Overlap{}, err
			}
			o.Children[name] = &child
		}
	}
	return o, nil
}

func readLink(path string) (Link, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Link{}, false, nil
	}
	if err != nil {
		return Link{}, false, fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return Link{}, false, nil
	}
	target, err := os.Readlink(path)
	if err != nil {
		return Link{}, false, fmt.Errorf("read link %s: %w", path, err)
	}
	_, statErr := os.Stat(path)
	return Link{Target: filepath.ToSlash(target), Dangling: statErr != nil}, true, nil
}

func git(root string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func isLinkedWorktree(root string) (bool, error) {
	out, err := git(root, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return false, fmt.Errorf("%s is not a git repository: %w", root, err)
	}
	lines := strings.Fields(out)
	if len(lines) != 2 {
		return false, fmt.Errorf("unexpected git rev-parse output %q", out)
	}
	return canonical(lines[0]) != canonical(lines[1]), nil
}

// heldLocks returns the Polaris lock files that are currently held. Instance
// locks are flocks, probed with lockfile.IsHeld, which neither creates nor
// writes the file. Merge locks are PID files created atomically, so they
// count as held while their PID is alive.
func heldLocks(root string) ([]string, error) {
	var held []string
	for _, rel := range []string{".polaris/polaris.lock", InstanceLockRel} {
		isHeld, err := lockfile.IsHeld(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		if isHeld {
			held = append(held, rel)
		}
	}
	for _, rel := range []string{".worktrees/.merge-lock", ".polaris/state/.merge-lock"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(string(data), "\n")
		if pid, err := strconv.Atoi(strings.TrimSpace(first)); err == nil && pid > 0 && procx.IsPIDAlive(pid) {
			held = append(held, rel)
		}
	}
	return held, nil
}

// scanWorktrees lists what lives under .worktrees/: registered worktrees at
// any depth, the merge lock, and other top-level entries. A top-level
// directory that only holds nested worktrees is not listed itself.
func scanWorktrees(root string) (entries []WorktreeEntry, prunable []string, err error) {
	dir := filepath.Join(root, ".worktrees")
	top, err := listDir(dir)
	if err != nil {
		return nil, nil, err
	}
	out, err := git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, nil, err
	}
	base := canonical(dir)
	worktreesDir := paths.New(root).Worktrees
	var registered []string
	for _, line := range strings.Split(out, "\n") {
		wt, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		rel, err := filepath.Rel(base, canonical(wt))
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		rel = filepath.ToSlash(rel)
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			prunable = append(prunable, rel)
			continue
		}
		registered = append(registered, rel)
	}
	sort.Strings(registered)

	destExists := func(rel string) bool {
		_, err := os.Lstat(filepath.Join(worktreesDir, filepath.FromSlash(rel)))
		return err == nil
	}
	for _, rel := range registered {
		entries = append(entries, WorktreeEntry{Rel: rel, Registered: true, DestExists: destExists(rel)})
	}
	for _, name := range top {
		switch {
		case name == ".merge-lock":
			entries = append(entries, WorktreeEntry{Rel: name, MergeLock: true})
		case contains(registered, name) || hasNested(registered, name):
			continue
		default:
			entries = append(entries, WorktreeEntry{Rel: name, DestExists: destExists(name)})
		}
	}
	return entries, prunable, nil
}

func hasNested(registered []string, dir string) bool {
	for _, rel := range registered {
		if strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

// findReferences maps each old path to the tracked files that mention it,
// excluding the two files migrate rewrites itself.
func findReferences(root string) (map[string][]string, error) {
	refs := map[string][]string{}
	for _, old := range referencedOldPaths {
		cmd := exec.Command("git", "grep", "-l", "-I", "-F", "-e", old, "--",
			".", ":(exclude).polaris.toml", ":(exclude).gitignore")
		cmd.Dir = root
		out, err := cmd.Output()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			continue // no matches
		}
		if err != nil {
			return nil, fmt.Errorf("git grep %s: %w", old, err)
		}
		for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f != "" {
				refs[old] = append(refs[old], f)
			}
		}
	}
	return refs, nil
}

// canonical resolves symlinks in p. When p does not exist, it resolves the
// longest existing ancestor and keeps the rest, so a missing path still
// compares equal to the same path spelled through a symlink.
func canonical(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}
