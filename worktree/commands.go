package worktree

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CreateOpts holds optional parameters for Create.
type CreateOpts struct {
	// From is the branch or commit to base the new worktree on. Empty means HEAD.
	From string
	// Branch is the branch the worktree checks out. Empty means the worktree
	// name.
	Branch string
}

// Create creates a new worktree and branch, symlinks local settings, and installs deps.
// An existing local branch named o.Branch is checked out instead of created.
func (a *App) Create(name string, opts ...CreateOpts) error {
	var o CreateOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	wtPath := WorktreePath(a.Root, name)
	branch := strings.TrimSpace(o.Branch)
	if branch == "" {
		branch = name
	}

	if err := ensureWorktreesIgnored(a.layout().GitignoreFile); err != nil {
		return fmt.Errorf("ignore worktrees dir: %w", err)
	}

	if _, err := os.Stat(wtPath); err == nil {
		return fmt.Errorf("worktree '%s' already exists at %s", name, wtPath)
	}

	a.info(fmt.Sprintf("Creating worktree at %s...", wtPath))
	addArgs := []string{"worktree", "add", wtPath, "-b", branch}
	if o.From != "" {
		addArgs = append(addArgs, o.From)
	}
	if err := a.gitRunWithDetails(addArgs...); err != nil {
		// Reuse an existing local branch if it already exists but has no worktree path.
		if a.branchExists(branch) {
			if retryErr := a.gitRunWithDetails("worktree", "add", wtPath, branch); retryErr == nil {
				goto created
			}
		}
		return fmt.Errorf("failed to create worktree: %w", err)
	}

created:
	settingsPath := filepath.Join(a.Root, ".claude", "settings.local.json")
	if _, err := os.Stat(settingsPath); err == nil {
		wtClaudeDir := filepath.Join(wtPath, ".claude")
		_ = os.MkdirAll(wtClaudeDir, 0o755)
		_ = os.Symlink(settingsPath, filepath.Join(wtClaudeDir, "settings.local.json"))
		a.info("Symlinked .claude/settings.local.json")
	}

	a.installDeps(wtPath)

	a.printf("\nWorktree ready: %s (branch: %s)\n", wtPath, branch)
	return nil
}

// Exec runs a command inside the named worktree.
func (a *App) Exec(name string, args []string) error {
	wtPath := WorktreePath(a.Root, name)
	if _, err := os.Stat(wtPath); os.IsNotExist(err) {
		return fmt.Errorf("worktree '%s' does not exist at %s", name, wtPath)
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = wtPath
	cmd.Stdin = os.Stdin
	cmd.Stdout = a.stdout()
	cmd.Stderr = a.stderr()

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return &ExitError{Code: exitErr.ExitCode()}
		}
		return err
	}
	return nil
}
