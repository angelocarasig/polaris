// Package paths is the single source of truth for where Polaris keeps its
// files inside a project. Everything Polaris-specific lives under one
// self-contained .polaris/ directory at the project root.
package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Relative paths, for config defaults that must not hold absolute paths.
const (
	// DirName is the name of the Polaris directory at the project root.
	DirName = ".polaris"
	// ConfigRel is the project config path relative to the project root.
	ConfigRel = ".polaris/config.toml"
	// SkillsRel is the project skills directory relative to the project root.
	SkillsRel = ".polaris/skills"
)

// Layout holds the absolute path of every Polaris file and directory in a
// project. It is a plain value; constructing one performs no file I/O.
type Layout struct {
	// Root is <project>/.polaris.
	Root string
	// Config is .polaris/config.toml.
	Config string
	// GitignoreFile is .polaris/.gitignore.
	GitignoreFile string
	// State is .polaris/state, the gitignored runtime state directory.
	State string
	// Worktrees is .polaris/worktrees, one worktree per active order.
	Worktrees string
	// Skills is .polaris/skills, project-specific skills.
	Skills string
	// Hooks is .polaris/hooks, Claude Code hook scripts.
	Hooks string
	// Brain is .polaris/brain, learnings and plans.
	Brain string
	// Todos is .polaris/todos.md, the local tracker backlog.
	Todos string
	// ProofFlows is .polaris/proof/flows, the AXe flows. The optional PR body
	// template lives beside it, at .polaris/proof/pr-body.md.
	ProofFlows string
	// ProofBaseline is .polaris/state/proof-baseline, the proof baselines
	// keyed by commit (`polaris proof config`'s baseline_dir). It is a
	// sibling of state/proof/, not inside it, so it can never collide with an
	// order ID.
	ProofBaseline string
	// MergeLock is .polaris/state/.merge-lock.
	MergeLock string
	// LegacyConfig is <project>/.polaris.toml, the pre-layout config file.
	LegacyConfig string
}

// New returns the Layout for the project rooted at root. It only makes root
// absolute and clean; it does not touch the filesystem otherwise.
func New(root string) Layout {
	project := filepath.Clean(root)
	if abs, err := filepath.Abs(project); err == nil {
		project = abs
	}
	base := filepath.Join(project, DirName)
	state := filepath.Join(base, "state")
	return Layout{
		Root:          base,
		Config:        filepath.Join(base, "config.toml"),
		GitignoreFile: filepath.Join(base, ".gitignore"),
		State:         state,
		Worktrees:     filepath.Join(base, "worktrees"),
		Skills:        filepath.Join(base, "skills"),
		Hooks:         filepath.Join(base, "hooks"),
		Brain:         filepath.Join(base, "brain"),
		Todos:         filepath.Join(base, "todos.md"),
		ProofFlows:    filepath.Join(base, "proof", "flows"),
		ProofBaseline: filepath.Join(state, "proof-baseline"),
		MergeLock:     filepath.Join(state, ".merge-lock"),
		LegacyConfig:  filepath.Join(project, ".polaris.toml"),
	}
}

// ErrInvalidOrderID reports an order ID that cannot be used as a single path
// segment.
var ErrInvalidOrderID = errors.New("invalid order id")

// ProofState returns state/proof/<order>, the directory holding an order's
// proof media and manifest. The order ID must be a single, non-empty path
// segment: separators, "." and ".." are rejected.
func (l Layout) ProofState(order string) (string, error) {
	if err := checkOrderSegment(order); err != nil {
		return "", err
	}
	return filepath.Join(l.State, "proof", order), nil
}

// LandState returns state/land/<order>, where the land skill's scripts keep
// an order's files (pr.json, tests.json, tests.sha). The order ID is checked
// as for ProofState.
func (l Layout) LandState(order string) (string, error) {
	if err := checkOrderSegment(order); err != nil {
		return "", err
	}
	return filepath.Join(l.State, "land", order), nil
}

func checkOrderSegment(order string) error {
	switch {
	case order == "", order == ".", order == "..":
		return fmt.Errorf("%w: %q", ErrInvalidOrderID, order)
	case strings.ContainsAny(order, `/\`), strings.ContainsRune(order, filepath.Separator):
		return fmt.Errorf("%w: %q contains a path separator", ErrInvalidOrderID, order)
	}
	return nil
}

// InWorktrees reports whether p lies strictly inside the worktrees directory.
// Symlinks are resolved on both sides, so a path under macOS /var matches a
// worktrees directory under /private/var and vice versa.
func (l Layout) InWorktrees(p string) bool {
	if p == "" {
		return false
	}
	base := resolve(l.Worktrees)
	target := resolve(p)
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolve returns an absolute, clean path with symlinks evaluated. When the
// path does not exist yet, symlinks are evaluated on its deepest existing
// ancestor and the missing tail is re-appended.
func resolve(p string) string {
	p = filepath.Clean(p)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	var tail []string
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...))
		} else if !errors.Is(err, os.ErrNotExist) {
			return p
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}
