package proof

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// staleCheckTimeout bounds one git diff, so a wedged git cannot stall a
// caller.
const staleCheckTimeout = 5 * time.Second

// Stale reports whether proof registered at commit from is out of date at
// commit to, in the repository containing dir: code changed between them.
// Changes only to markdown files or .polaris/brain/ do not count, so later
// docs commits leave proof current. With no to nothing is stale. A proof
// item without a commit counts as stale: it cannot be shown to be current.
// So does a value that is not a hex commit SHA: both come from files agents
// can write, and must never reach git as an option. When git cannot compare
// the two (an unknown commit, a timeout), the proof is stale and err says
// why; only answers with a nil err are final.
func Stale(dir, from, to string) (bool, error) {
	switch {
	case to == "":
		return false, nil
	case from == "":
		return true, nil
	case !IsCommitSHA(from), !IsCommitSHA(to):
		return true, nil
	case from == to:
		return false, nil
	}
	changed, err := CodeChanged(dir, from, to)
	if err != nil {
		return true, err
	}
	return changed, nil
}

// CodeChanged runs git diff between the two commits and reports whether any
// changed path is code.
func CodeChanged(dir, from, to string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), staleCheckTimeout)
	defer cancel()
	// --no-renames lists both sides of a rename, so moving code into a
	// markdown file still counts. -z keeps unusual paths unquoted.
	// --end-of-options stops git reading either revision as an option, as a
	// second guard behind IsCommitSHA.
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

// IsCommitSHA reports whether s is a hex commit SHA, safe to hand to git.
func IsCommitSHA(s string) bool {
	return commitSHA.MatchString(s)
}

// isProseOnlyPath reports whether a repository path, in git's slash form, is
// documentation or brain content that cannot invalidate proof.
func isProseOnlyPath(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".md") || strings.HasPrefix(path, ".polaris/brain/")
}
