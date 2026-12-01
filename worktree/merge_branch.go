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
// files in the outcome. Merging a branch already merged changes nothing. A
// worktree with uncommitted changes is refused, so no change is left out of
// the merge commit unseen.
func MergeBranch(ctx context.Context, worktreePath, branch, message string) (MergeOutcome, error) {
	if _, err := mergeGit(ctx, worktreePath, "rev-parse", "--verify", "--quiet", branch+"^{commit}"); err != nil {
		return MergeOutcome{}, fmt.Errorf("branch %s not found: %w", branch, err)
	}
	status, err := mergeGit(ctx, worktreePath, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return MergeOutcome{}, err
	}
	if dirty := porcelainPaths(status); len(dirty) > 0 {
		return MergeOutcome{}, fmt.Errorf("worktree %s has uncommitted changes (%s); commit or remove them, then merge %s",
			worktreePath, strings.Join(dirty, ", "), branch)
	}
	_, mergeErr := mergeGit(ctx, worktreePath, "merge", "--no-ff", "--no-edit", "-m", message, branch)
	if mergeErr != nil {
		// -z: paths as they are, not quoted or split at spaces.
		out, err := mergeGit(ctx, worktreePath, "diff", "--name-only", "--diff-filter=U", "-z")
		var conflicts []string
		for _, path := range strings.Split(out, "\x00") {
			if path != "" {
				conflicts = append(conflicts, path)
			}
		}
		if err != nil || len(conflicts) == 0 {
			return MergeOutcome{}, fmt.Errorf("merge %s: %w", branch, mergeErr)
		}
		if _, err := mergeGit(ctx, worktreePath, "merge", "--abort"); err != nil {
			return MergeOutcome{}, fmt.Errorf("abort conflicting merge of %s: %w", branch, err)
		}
		head, err := mergeGit(ctx, worktreePath, "rev-parse", "HEAD")
		if err != nil {
			return MergeOutcome{}, err
		}
		outcome := MergeOutcome{Head: strings.TrimSpace(head), Conflicts: conflicts}
		return outcome, &MergeConflictError{Branch: branch, Err: mergeErr}
	}
	head, err := mergeGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return MergeOutcome{}, err
	}
	return MergeOutcome{Head: strings.TrimSpace(head), Conflicts: []string{}}, nil
}

// BranchSubjects lists the subjects of the commits branch would bring into
// the branch checked out at worktreePath, oldest first, merges left out.
func BranchSubjects(ctx context.Context, worktreePath, branch string) ([]string, error) {
	out, err := mergeGit(ctx, worktreePath, "log", "--no-merges", "--reverse", "--format=%s", "HEAD.."+branch, "--")
	if err != nil {
		return nil, err
	}
	var subjects []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			subjects = append(subjects, line)
		}
	}
	return subjects, nil
}

// porcelainPaths returns the paths of `git status --porcelain=v1 -z`
// output: "XY path" entries separated by NULs, a rename or copy followed by
// its source path as an entry of its own.
func porcelainPaths(out string) []string {
	var paths []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		paths = append(paths, entry[3:])
		if entry[0] == 'R' || entry[0] == 'C' {
			i++
		}
	}
	return paths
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
