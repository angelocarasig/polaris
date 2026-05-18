package snapshot

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// staleCheckTimeout bounds one git diff, so a wedged git cannot stall a
// snapshot.
const staleCheckTimeout = 5 * time.Second

// staleCacheMax caps the staleness cache. Past it the cache is cleared.
const staleCacheMax = 4096

// staleChecker decides whether proof registered at one commit is out of date
// at another. The answer for a commit pair never changes, so it is cached:
// snapshots are rebuilt on every broadcast and would otherwise run git once
// per proof item each time. Safe for concurrent use.
type staleChecker struct {
	mu    sync.Mutex
	cache map[staleKey]bool
}

type staleKey struct{ dir, from, to string }

// proofStale is shared by every snapshot build.
var proofStale = &staleChecker{cache: map[staleKey]bool{}}

// isStale reports whether code changed between from (the commit a proof item
// was registered at) and to (the order's head) in the repository containing
// dir. Changes only to markdown files or .polaris/brain/ do not count, so
// later docs and reflect commits leave proof current. With no head yet
// nothing is stale. A proof item without a commit, or one git cannot compare
// (an unknown commit, a timeout), counts as stale: it cannot be shown to be
// current. So does a value that is not a hex commit SHA: both come from
// files agents can write, and must never reach git as an option. Only
// successful comparisons are cached.
func (c *staleChecker) isStale(dir, from, to string) bool {
	switch {
	case to == "":
		return false
	case from == "":
		return true
	case !isCommitSHA(from), !isCommitSHA(to):
		return true
	case from == to:
		return false
	}
	key := staleKey{dir, from, to}
	c.mu.Lock()
	stale, ok := c.cache[key]
	c.mu.Unlock()
	if ok {
		return stale
	}

	stale, err := codeChanged(dir, from, to)
	if err != nil {
		// Not cached: a timeout may pass, and the next snapshot retries.
		return true
	}
	c.mu.Lock()
	if len(c.cache) >= staleCacheMax {
		clear(c.cache)
	}
	c.cache[key] = stale
	c.mu.Unlock()
	return stale
}

// codeChanged runs git diff between the two commits and reports whether any
// changed path is code.
func codeChanged(dir, from, to string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), staleCheckTimeout)
	defer cancel()
	// --no-renames lists both sides of a rename, so moving code into a
	// markdown file still counts. -z keeps unusual paths unquoted.
	// --end-of-options stops git reading either revision as an option, as a
	// second guard behind isCommitSHA.
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "diff", "--name-only", "--no-renames", "-z", "--end-of-options", from, to)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("git diff %s %s in %s: %w", from, to, dir, err)
	}
	for _, path := range strings.Split(stdout.String(), "\x00") {
		if path != "" && !isProseOnlyPath(path) {
			return true, nil
		}
	}
	return false, nil
}

// commitSHA matches an abbreviated or full git object name: SHA-1 or SHA-256,
// lowercase hex.
var commitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// isCommitSHA reports whether s is a hex commit SHA, safe to hand to git.
func isCommitSHA(s string) bool {
	return commitSHA.MatchString(s)
}

// isProseOnlyPath reports whether a repository path, in git's slash form, is
// documentation or brain content that cannot invalidate proof.
func isProseOnlyPath(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".md") || strings.HasPrefix(path, ".polaris/brain/")
}
