package worktree

import (
	"fmt"
	"os"
	"strings"
)

// settingsSymlinkPath is the symlink Create adds to each worktree. It points
// at the main checkout's local settings and is never committed.
const settingsSymlinkPath = ".claude/settings.local.json"

// commitExcludes are the paths CommitAll never stages: the settings symlink,
// and Polaris and Claude Code runtime directories, which a user project may
// not gitignore.
var commitExcludes = []string{
	settingsSymlinkPath,
	".polaris/state",
	".polaris/worktrees",
	".claude/worktrees",
}

// BranchExists reports whether a local branch named branch exists.
func (a *App) BranchExists(branch string) bool {
	return a.branchExists(branch)
}

// DeleteBranch force-deletes exactly the local branch named branch. Unlike
// Cleanup it never guesses the branch from a worktree name. A branch that
// does not exist is not an error.
func (a *App) DeleteBranch(branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return fmt.Errorf("delete branch: branch name empty")
	}
	if !a.branchExists(branch) {
		return nil
	}
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("delete branch %s: name starts with a dash", branch)
	}
	if err := a.gitRunWithDetails("branch", "-D", branch); err != nil {
		return fmt.Errorf("delete branch %s: %w", branch, err)
	}
	return nil
}

// RemoveWorktree removes the named worktree without force and keeps its
// branch. Git refuses when the worktree has local changes, and so does
// RemoveWorktree.
func (a *App) RemoveWorktree(name string) error {
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return err
	}
	if err := a.gitRunWithDetails("worktree", "remove", wtPath); err != nil {
		return fmt.Errorf("remove worktree %s: %w", name, err)
	}
	return nil
}

// Head returns the commit SHA checked out in the named worktree.
func (a *App) Head(name string) (string, error) {
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return "", err
	}
	sha, err := a.gitOutput("-C", wtPath, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("read head of worktree %s: %w", name, err)
	}
	return sha, nil
}

// CommitAll commits every change in the named worktree with message and
// returns the worktree's head SHA. A clean worktree makes no commit.
func (a *App) CommitAll(name, message string) (string, error) {
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return "", err
	}
	addArgs := []string{"-C", wtPath, "add", "-A", "--", "."}
	for _, path := range commitExcludes {
		addArgs = append(addArgs, ":(exclude)"+path)
	}
	if err := a.gitRunWithDetails(addArgs...); err != nil {
		return "", fmt.Errorf("stage changes in worktree %s: %w", name, err)
	}
	if a.git("-C", wtPath, "diff", "--cached", "--quiet").Run() != nil {
		if err := a.gitRunWithDetails("-C", wtPath, "commit", "-m", message); err != nil {
			return "", fmt.Errorf("commit worktree %s: %w", name, err)
		}
	}
	return a.Head(name)
}

func (a *App) existingWorktreePath(name string) (string, error) {
	wtPath := a.resolveWorktreePath(strings.TrimSpace(name))
	if _, err := os.Stat(wtPath); err != nil {
		return "", fmt.Errorf("worktree %s not found at %s: %w", name, wtPath, err)
	}
	return wtPath, nil
}
