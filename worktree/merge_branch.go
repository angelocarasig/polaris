package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// MergeOutcome is what merging a branch into a worktree did: the worktree's
// head afterwards, and the files that conflicted when the merge stopped.
type MergeOutcome struct {
	Head      string   `json:"head"`
	Conflicts []string `json:"conflicts"`
}

// MergeBranch merges branch into the branch checked out at worktreePath with
// a merge commit named message. A conflict aborts the merge, leaving the
// worktree as it was, and returns a *MergeConflictError with the conflicting
// files in the outcome. Merging a branch already merged changes nothing.
func MergeBranch(ctx context.Context, worktreePath, branch, message string) (MergeOutcome, error) {
	if _, err := mergeGit(ctx, worktreePath, "rev-parse", "--verify", "--quiet", branch+"^{commit}"); err != nil {
		return MergeOutcome{}, fmt.Errorf("branch %s not found: %w", branch, err)
	}
	_, mergeErr := mergeGit(ctx, worktreePath, "merge", "--no-ff", "--no-edit", "-m", message, branch)
	if mergeErr != nil {
		conflicts, err := mergeGit(ctx, worktreePath, "diff", "--name-only", "--diff-filter=U")
		if err != nil || strings.TrimSpace(conflicts) == "" {
			return MergeOutcome{}, fmt.Errorf("merge %s: %w", branch, mergeErr)
		}
		if _, err := mergeGit(ctx, worktreePath, "merge", "--abort"); err != nil {
			return MergeOutcome{}, fmt.Errorf("abort conflicting merge of %s: %w", branch, err)
		}
		head, err := mergeGit(ctx, worktreePath, "rev-parse", "HEAD")
		if err != nil {
			return MergeOutcome{}, err
		}
		outcome := MergeOutcome{Head: strings.TrimSpace(head), Conflicts: strings.Fields(conflicts)}
		return outcome, &MergeConflictError{Branch: branch, Err: mergeErr}
	}
	head, err := mergeGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return MergeOutcome{}, err
	}
	return MergeOutcome{Head: strings.TrimSpace(head), Conflicts: []string{}}, nil
}

func mergeGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}
