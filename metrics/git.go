package metrics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/enforce"
)

// monthLayout is how the report names a month.
const monthLayout = "2006-01"

// Months is the n months ending with now's, oldest first.
func Months(now time.Time, n int) []string {
	first := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	months := make([]string, n)
	for i := range n {
		months[i] = first.AddDate(0, i-n+1, 0).Format(monthLayout)
	}
	return months
}

// monthStart is the first instant of month, and monthEnd the first of the
// next.
func monthStart(month string) time.Time {
	t, _ := time.Parse(monthLayout, month)
	return t
}

func monthEnd(month string) time.Time { return monthStart(month).AddDate(0, 1, 0) }

// revertBody is the line `git revert` writes into a revert's message.
var revertBody = regexp.MustCompile(`(?m)^This reverts commit [0-9a-f]{7,64}`)

// isRevert reports a commit that undoes another: `git revert`'s subject or
// the line it writes, which a reworded revert keeps.
func isRevert(message string) bool {
	return strings.HasPrefix(message, `Revert "`) || revertBody.MatchString(message)
}

// Reverts counts ref's first-parent commits in each month, by commit date,
// and how many of them are reverts.
func Reverts(ctx context.Context, dir, ref string, months []string) ([]RevertMonth, error) {
	out := make([]RevertMonth, len(months))
	index := make(map[string]int, len(months))
	for i, m := range months {
		out[i] = RevertMonth{Month: m}
		index[m] = i
	}
	if len(months) == 0 {
		return out, nil
	}
	log, err := gitOut(ctx, dir, "log", "--first-parent", "--format=%cI%x1f%B%x1e",
		"--since="+monthStart(months[0]).Format(time.RFC3339),
		"--until="+monthEnd(months[len(months)-1]).Add(-time.Second).Format(time.RFC3339),
		"--end-of-options", ref, "--")
	if err != nil {
		return nil, err
	}
	for _, record := range strings.Split(log, "\x1e") {
		date, message, ok := strings.Cut(strings.TrimLeft(record, "\n"), "\x1f")
		if !ok {
			continue
		}
		when, err := time.Parse(time.RFC3339, date)
		if err != nil {
			return nil, fmt.Errorf("git log date %q: %w", date, err)
		}
		i, ok := index[when.UTC().Format(monthLayout)]
		if !ok {
			continue
		}
		out[i].Commits++
		if isRevert(message) {
			out[i].Reverts++
		}
	}
	return out, nil
}

// MonthEnds is ref's last first-parent commit by each month's end, for the
// months that have one.
func MonthEnds(ctx context.Context, dir, ref string, months []string) ([]MonthSHA, error) {
	var out []MonthSHA
	for _, m := range months {
		sha, err := gitOut(ctx, dir, "rev-list", "-1", "--first-parent",
			"--before="+monthEnd(m).Add(-time.Second).Format(time.RFC3339), "--end-of-options", ref, "--")
		if err != nil {
			return nil, err
		}
		if sha = strings.TrimSpace(sha); sha != "" {
			out = append(out, MonthSHA{Month: m, SHA: sha})
		}
	}
	return out, nil
}

// Ratchets counts each ratchet pattern at commit sha, in the patterns'
// order.
func Ratchets(ctx context.Context, dir, sha string, patterns []config.RatchetPattern) ([]NamedCount, error) {
	counts, err := enforce.CountAt(ctx, dir, sha, patterns)
	if err != nil {
		return nil, err
	}
	out := make([]NamedCount, 0, len(patterns))
	for _, p := range patterns {
		out = append(out, NamedCount{Name: p.Name, Count: counts[p.Name]})
	}
	return out, nil
}

// Comments counts the comment lines in the whole tree at commit sha, as the
// audit's comment check finds them: script (comments.sh) run from the empty
// tree to sha.
func Comments(ctx context.Context, dir, sha, script string) (int, error) {
	empty, err := emptyTree(ctx, dir)
	if err != nil {
		return 0, err
	}
	cmd := exec.CommandContext(ctx, "sh", script, empty, sha)
	cmd.Dir = dir
	killGroupOnCancel(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return strings.Count(strings.TrimRight(stdout.String(), "\n"), "\n") + 1, nil
	default:
		return 0, fmt.Errorf("comment check at %s: %w: %s", short(sha), err, strings.TrimSpace(stderr.String()))
	}
}

// emptyTree is the repository's empty tree object, in its hash format.
func emptyTree(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "hash-object", "-t", "tree", "--stdin")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git hash-object of the empty tree in %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// fileAt is a file's content at commit sha; ok is false when it has none.
func fileAt(ctx context.Context, dir, sha, path string) (content []byte, ok bool, err error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "blob", "--end-of-options", sha+":"+path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 128 {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("git cat-file %s:%s: %w: %s", short(sha), path, err, strings.TrimSpace(stderr.String()))
	}
	return out, true, nil
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
