package worktree

import (
	"fmt"
	"os"
	"path/filepath"
)

// Move relocates a linked worktree to dest with `git worktree move`, then runs
// `git worktree repair` so git's administrative files point at the new
// location. A plain file move would leave git's metadata pointing at the old
// path and the worktree prunable.
//
// name is either a worktree name (resolved like other worktree commands) or
// an absolute path to the worktree. Pass an absolute path when the name could
// be ambiguous across worktree locations. dest must not exist; its parent
// directories are created. When dest lies inside .polaris/worktrees, the
// .polaris/.gitignore worktrees rule is ensured first.
func (a *App) Move(name, dest string) error {
	src := name
	if !filepath.IsAbs(src) {
		src = a.resolveWorktreePath(name)
	}
	if !IsRealWorktree(src) {
		return fmt.Errorf("worktree '%s' does not exist at %s", name, src)
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(a.Root, dest)
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("move worktree '%s': destination %s already exists", name, dest)
	}

	if a.layout().InWorktrees(dest) {
		if err := ensureWorktreesIgnored(a.layout().GitignoreFile); err != nil {
			return fmt.Errorf("ignore worktrees dir: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(dest), err)
	}
	if err := a.gitRunWithDetails("worktree", "move", src, dest); err != nil {
		return fmt.Errorf("move worktree '%s' to %s: %w", name, dest, err)
	}
	if err := a.gitRunWithDetails("worktree", "repair", dest); err != nil {
		return fmt.Errorf("repair worktree at %s: %w", dest, err)
	}
	return nil
}
