package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxDiffBytes caps the diff DiffWorktree returns. Past it the diff is cut
// at the last whole line and marked truncated, so one generated file cannot
// exhaust memory or the browser.
const MaxDiffBytes = 5 << 20

// gitWaitDelay bounds how long a killed git may hold its pipes open.
const gitWaitDelay = 2 * time.Second

// DiffResult holds the unified diff of a worktree branch.
type DiffResult struct {
	Diff string `json:"diff"`
	// Truncated reports that the diff was cut at MaxDiffBytes.
	Truncated bool `json:"truncated"`
}

// ErrInvalidBaseSHA reports a base that is not a hex commit SHA.
var ErrInvalidBaseSHA = errors.New("base is not a commit sha")

// commitSHA matches an abbreviated or full git object name: SHA-1 or SHA-256,
// lowercase hex.
var commitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// DiffWorktree computes the diff of the worktree's HEAD against baseSHA, the
// commit its branch started from (or was last rebased onto), with renames
// detected. With baseSHA empty it diffs against the merge base of HEAD and
// origin's default branch: local main goes stale when merges happen on
// GitHub. baseSHA comes from state files, so it must be a hex commit SHA;
// --end-of-options is a second guard against it reaching git as an option.
// A diff over MaxDiffBytes is truncated.
func DiffWorktree(ctx context.Context, worktreePath, baseSHA string) (DiffResult, error) {
	return diffWorktree(ctx, worktreePath, baseSHA, MaxDiffBytes)
}

func diffWorktree(ctx context.Context, worktreePath, baseSHA string, maxBytes int64) (DiffResult, error) {
	if _, err := os.Stat(worktreePath); err != nil {
		return DiffResult{}, fmt.Errorf("worktree path not found: %s", worktreePath)
	}
	if baseSHA != "" && !commitSHA.MatchString(baseSHA) {
		return DiffResult{}, fmt.Errorf("%w: %q", ErrInvalidBaseSHA, baseSHA)
	}

	absPath, err := filepath.Abs(worktreePath)
	if err != nil {
		return DiffResult{}, fmt.Errorf("resolve absolute path: %w", err)
	}

	base := baseSHA
	if base == "" {
		base, err = originMergeBase(ctx, absPath)
		if err != nil {
			return DiffResult{}, err
		}
	}

	// The explicit prefixes override diff.noprefix and diff.mnemonicPrefix,
	// so the UI's parser always sees a/ and b/.
	diff, truncated, err := gitLimited(ctx, absPath, maxBytes, "diff", "-M", "--no-ext-diff", "--no-textconv", "--no-color",
		"--src-prefix=a/", "--dst-prefix=b/", "--end-of-options", base+"...HEAD")
	if err != nil {
		return DiffResult{}, fmt.Errorf("git diff %s...HEAD: %w", base, err)
	}
	return DiffResult{Diff: diff, Truncated: truncated}, nil
}

// originMergeBase returns the merge base of HEAD and origin's default branch.
func originMergeBase(ctx context.Context, repoPath string) (string, error) {
	upstream := "origin/" + discoverBaseBranch(ctx, repoPath)
	sha, err := gitRaw(ctx, repoPath, "merge-base", "--end-of-options", upstream, "HEAD")
	if err != nil {
		return "", fmt.Errorf("merge base of %s and HEAD not found: %w", upstream, err)
	}
	sha = strings.TrimSpace(sha)
	if !commitSHA.MatchString(sha) {
		return "", fmt.Errorf("%w: merge base %q", ErrInvalidBaseSHA, sha)
	}
	return sha, nil
}

// discoverBaseBranch returns the default branch name from origin/HEAD,
// falling back to "main" on any error.
func discoverBaseBranch(ctx context.Context, repoPath string) string {
	out, err := gitRaw(ctx, repoPath, "symbolic-ref", "refs/remotes/origin/HEAD")
	if err != nil {
		return "main"
	}
	ref := strings.TrimSpace(out)
	// ref looks like "refs/remotes/origin/main" — extract branch name.
	if name := strings.TrimPrefix(ref, "refs/remotes/origin/"); name != ref {
		// Guard against ref names starting with "-" which git would
		// interpret as option flags.
		if strings.HasPrefix(name, "-") {
			return "main"
		}
		return name
	}
	return "main"
}

// gitRaw runs git in repoPath and returns its stdout untrimmed: a diff's
// trailing context line may be a lone space.
func gitRaw(ctx context.Context, repoPath string, args ...string) (string, error) {
	full := append([]string{"-C", repoPath}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", withStderr(err, &stderr)
	}
	return stdout.String(), nil
}

// gitLimited runs git in repoPath and returns at most maxBytes of its stdout.
// Past the cap it stops reading, kills git and waits for it to exit, then
// returns the output cut at its last whole line with truncated set.
func gitLimited(ctx context.Context, repoPath string, maxBytes int64, args ...string) (out string, truncated bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	full := append([]string{"-C", repoPath}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.WaitDelay = gitWaitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	if err := cmd.Start(); err != nil {
		return "", false, err
	}

	data, readErr := io.ReadAll(io.LimitReader(stdout, maxBytes+1))
	if readErr != nil || int64(len(data)) > maxBytes {
		// Cancelling kills git; Wait reaps it. Its exit error is expected.
		cancel()
		_ = cmd.Wait()
		if readErr != nil {
			return "", false, fmt.Errorf("read git output: %w", readErr)
		}
		data = data[:maxBytes]
		if cut := bytes.LastIndexByte(data, '\n'); cut >= 0 {
			data = data[:cut+1]
		}
		return string(data), true, nil
	}
	if err := cmd.Wait(); err != nil {
		return "", false, withStderr(err, &stderr)
	}
	return string(data), false, nil
}

func withStderr(err error, stderr *bytes.Buffer) error {
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

func gitOutput(repoPath string, args ...string) (string, error) {
	full := append([]string{"-C", repoPath}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
