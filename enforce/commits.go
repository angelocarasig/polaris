package enforce

import (
	"context"
	"fmt"
	"strings"

	"github.com/angelocarasig/polaris/internal/commitmsg"
)

// CommitFinding is a commit whose message breaks the one-line format or
// mentions AI.
type CommitFinding struct {
	SHA     string
	Subject string
	Problem string
}

// CheckCommits checks the message of every commit from base, exclusive, to
// HEAD in dir, oldest first: the one-line format and AI mentions, by the
// rules Polaris writes commits with. Merge commits are skipped; the
// commits they bring in are checked.
func CheckCommits(ctx context.Context, dir, base string) ([]CommitFinding, error) {
	if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return nil, fmt.Errorf("base commit %s not found in %s", shortSHA(base), dir)
	}
	out, err := gitOutput(ctx, dir, "log", "--reverse", "--no-merges", "--format=%H%x00%B%x00", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(out), "\x00")
	var findings []CommitFinding
	for i := 0; i+1 < len(fields); i += 2 {
		sha := strings.TrimSpace(fields[i])
		message := strings.TrimRight(fields[i+1], "\n")
		var problems []string
		if err := commitmsg.Check(message); err != nil {
			problems = append(problems, err.Error())
		}
		if mentions := commitmsg.Mentions(message); len(mentions) > 0 {
			problems = append(problems, "mentions AI ("+strings.Join(mentions, ", ")+")")
		}
		if len(problems) > 0 {
			subject, _, _ := strings.Cut(message, "\n")
			findings = append(findings, CommitFinding{SHA: sha, Subject: subject, Problem: strings.Join(problems, "; ")})
		}
	}
	return findings, nil
}
