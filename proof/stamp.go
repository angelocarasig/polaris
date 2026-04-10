package proof

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Stamp returns the HEAD commit of the git worktree at dir and whether the
// worktree has uncommitted changes, untracked files included.
//
// Paths in ignore (typically the proof files being registered, which agents
// often write inside the worktree) do not count as changes: otherwise every
// fresh screenshot would mark its own proof dirty.
func Stamp(ctx context.Context, dir string, ignore ...string) (sha string, dirty bool, err error) {
	head, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false, err
	}
	status, err := git(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return "", false, err
	}

	skip := make(map[string]bool, len(ignore))
	for _, p := range ignore {
		if rel, ok := relativeTo(top, p); ok {
			skip[rel] = true
		}
	}
	for _, path := range statusPaths(status) {
		if !skip[path] {
			return head, true, nil
		}
	}
	return head, false, nil
}

// statusPaths extracts the paths from `git status --porcelain=v1 -z` output.
// Renames and copies carry a second (source) path, which is skipped.
func statusPaths(out string) []string {
	fields := strings.Split(out, "\x00")
	var paths []string
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		paths = append(paths, f[3:])
		if f[0] == 'R' || f[0] == 'C' {
			i++
		}
	}
	return paths
}

// relativeTo returns p relative to root, in git's slash form, when p lies
// inside root. Symlinks are resolved on both sides (macOS /var vs
// /private/var).
func relativeTo(root, p string) (string, bool) {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s in %s: %w: %s", strings.Join(args, " "), dir, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}
