package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// PatchesLanded reports whether every commit of the local branch is, by
// patch, on the integration branch (local or on origin) or on one of the
// local branches others: against at least one of them `git cherry` does
// not list it as new. Rebases and cherry-picks change SHAs, so ancestry
// alone would miss them. A branch to compare with that does not exist is
// skipped.
func (a *App) PatchesLanded(branch string, others ...string) (bool, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false, fmt.Errorf("check branch %q landed: invalid branch name", branch)
	}
	if !a.branchExists(branch) {
		return false, fmt.Errorf("check branch %s landed: branch not found", branch)
	}
	base := a.integrationBranch()
	upstreams := []string{"refs/heads/" + base, "refs/remotes/origin/" + base}
	for _, other := range others {
		if other = strings.TrimSpace(other); other != "" && !strings.HasPrefix(other, "-") {
			upstreams = append(upstreams, "refs/heads/"+other)
		}
	}
	var unlanded map[string]bool
	checked := 0
	for _, upstream := range upstreams {
		if a.git("rev-parse", "--verify", "--quiet", upstream+"^{commit}").Run() != nil {
			continue
		}
		out, err := a.gitOutput("cherry", upstream, "refs/heads/"+branch)
		if err != nil {
			return false, fmt.Errorf("compare %s with %s: %w", branch, upstream, err)
		}
		missing := map[string]bool{}
		for _, line := range strings.Split(out, "\n") {
			if sha, ok := strings.CutPrefix(strings.TrimSpace(line), "+ "); ok && (unlanded == nil || unlanded[sha]) {
				missing[sha] = true
			}
		}
		unlanded = missing
		checked++
		if len(unlanded) == 0 {
			return true, nil
		}
	}
	if checked == 0 {
		return false, fmt.Errorf("check branch %s landed: none of %s exists", branch, strings.Join(upstreams, ", "))
	}
	return false, nil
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
		// git add exits 1 when an exclude pathspec names a gitignored path,
		// even though it stages everything else, so skip what git ignores
		// anyway: a project that ignores all of .polaris, say
		if a.gitIgnores(wtPath, path) {
			continue
		}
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

// Status lists the named worktree's uncommitted and untracked paths, left
// out what CommitAll never commits.
func (a *App) Status(name string) ([]string, error) {
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return nil, err
	}
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--", "."}
	for _, path := range commitExcludes {
		args = append(args, ":(exclude)"+path)
	}
	// Untrimmed: a status entry can start with a space.
	out, err := mergeGit(context.Background(), wtPath, args...)
	if err != nil {
		return nil, fmt.Errorf("status of worktree %s: %w", name, err)
	}
	return porcelainPaths(out), nil
}

// gitIgnores reports whether the worktree at wtPath ignores path. When git
// can't tell, it reports false, so the caller keeps its exclude.
func (a *App) gitIgnores(wtPath, path string) bool {
	return a.git("-C", wtPath, "check-ignore", "-q", "--", path).Run() == nil
}

// MergeBase returns the best common ancestor of the named worktree's HEAD and
// upstream, a ref such as refs/remotes/origin/main: the commit a PR from the
// worktree's branch into upstream is diffed against.
func (a *App) MergeBase(name, upstream string) (string, error) {
	upstream = strings.TrimSpace(upstream)
	if upstream == "" {
		return "", fmt.Errorf("merge base of worktree %s: upstream empty", name)
	}
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return "", err
	}
	sha, err := a.gitOutput("-C", wtPath, "merge-base", "--end-of-options", "HEAD", upstream)
	if err != nil {
		return "", fmt.Errorf("merge base of worktree %s and %s not found: %w", name, upstream, err)
	}
	if !commitSHA.MatchString(sha) {
		return "", fmt.Errorf("%w: merge base %q", ErrInvalidBaseSHA, sha)
	}
	return sha, nil
}

// IsAncestor reports whether commit ancestor is descendant or one of its
// ancestors, in the repository of the named worktree. Both must be hex
// commit SHAs.
func (a *App) IsAncestor(name, ancestor, descendant string) (bool, error) {
	for _, sha := range []string{ancestor, descendant} {
		if !commitSHA.MatchString(sha) {
			return false, fmt.Errorf("%w: %q", ErrInvalidBaseSHA, sha)
		}
	}
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return false, err
	}
	err = a.git("-C", wtPath, "merge-base", "--is-ancestor", "--end-of-options", ancestor, descendant).Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 1:
		return false, nil
	default:
		return false, fmt.Errorf("check %s is an ancestor of %s in worktree %s: %w", ancestor, descendant, name, err)
	}
}

// RebaseResult is a finished rebase: the worktree's head before and after.
type RebaseResult struct {
	Before string
	Head   string
}

// Rebase rebases the branch checked out in the named worktree onto onto. A
// rebase left half-done by an interrupted run is aborted first, so it is
// never mistaken for a conflict. A rebase that stops on a conflict is
// aborted, leaving the worktree as it was, and a *MergeConflictError is
// returned. When ctx ends mid-rebase, git is stopped, the rebase aborted
// and ctx's error returned. Any other failure, such as local changes, is
// returned as is.
func (a *App) Rebase(ctx context.Context, name, onto string) (RebaseResult, error) {
	onto = strings.TrimSpace(onto)
	if onto == "" {
		return RebaseResult{}, fmt.Errorf("rebase worktree %s: target commit empty", name)
	}
	if strings.HasPrefix(onto, "-") {
		return RebaseResult{}, fmt.Errorf("rebase worktree %s: target %q starts with a dash", name, onto)
	}
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return RebaseResult{}, err
	}
	if a.rebaseInProgress(wtPath) {
		if err := a.gitRunWithDetails("-C", wtPath, "rebase", "--abort"); err != nil {
			return RebaseResult{}, fmt.Errorf("abort leftover rebase of worktree %s: %w", name, err)
		}
	}
	before, err := a.Head(name)
	if err != nil {
		return RebaseResult{}, err
	}
	if rebaseErr := gitRunContext(ctx, wtPath, "rebase", onto); rebaseErr != nil {
		if !a.rebaseInProgress(wtPath) {
			if ctx.Err() != nil {
				return RebaseResult{}, fmt.Errorf("rebase worktree %s onto %s: %w", name, onto, ctx.Err())
			}
			return RebaseResult{}, fmt.Errorf("rebase worktree %s onto %s: %w", name, onto, rebaseErr)
		}
		if abortErr := a.gitRunWithDetails("-C", wtPath, "rebase", "--abort"); abortErr != nil {
			return RebaseResult{}, fmt.Errorf("abort rebase of worktree %s: %w", name, abortErr)
		}
		if ctx.Err() != nil {
			return RebaseResult{}, fmt.Errorf("rebase worktree %s onto %s: %w", name, onto, ctx.Err())
		}
		// Read after the abort: mid-rebase, HEAD is detached.
		branch, _ := a.gitOutput("-C", wtPath, "branch", "--show-current")
		return RebaseResult{}, &MergeConflictError{Branch: branch, Err: rebaseErr}
	}
	head, err := a.Head(name)
	if err != nil {
		return RebaseResult{}, err
	}
	return RebaseResult{Before: before, Head: head}, nil
}

// gitRunContext runs git in dir until ctx ends, returning its output in the
// error when it fails.
func gitRunContext(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		if details := strings.TrimSpace(string(out)); details != "" {
			return fmt.Errorf("%w: %s", err, details)
		}
		return err
	}
	return nil
}

// rebaseInProgress reports whether the worktree at wtPath is stopped in the
// middle of a rebase.
func (a *App) rebaseInProgress(wtPath string) bool {
	for _, dir := range []string{"rebase-merge", "rebase-apply"} {
		path, err := a.gitOutput("-C", wtPath, "rev-parse", "--git-path", dir)
		if err != nil {
			continue
		}
		// --git-path answers relative to the directory git ran in.
		if !filepath.IsAbs(path) {
			path = filepath.Join(wtPath, path)
		}
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func (a *App) existingWorktreePath(name string) (string, error) {
	wtPath := a.resolveWorktreePath(strings.TrimSpace(name))
	if _, err := os.Stat(wtPath); err != nil {
		return "", fmt.Errorf("worktree %s not found at %s: %w", name, wtPath, err)
	}
	return wtPath, nil
}
