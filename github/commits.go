package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// CommitRef is how a commit relates to a PR: one the PR holds, or one on
// its base branch. SHA is the full SHA a link opens.
type CommitRef struct {
	SHA  string
	InPR bool
}

// PRCommits lists the full SHAs of the commits a PR holds, oldest first.
func (c *Client) PRCommits(ctx context.Context, number int) ([]string, error) {
	if err := validateNumber(number); err != nil {
		return nil, err
	}
	out, err := c.gh(ctx, "", "pr", "view", strconv.Itoa(number), "--json", "commits")
	if err != nil {
		return nil, err
	}
	var view struct {
		Commits []struct {
			Oid string `json:"oid"`
		} `json:"commits"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return nil, fmt.Errorf("decode gh pr view %d commits: %w", number, err)
	}
	shas := make([]string, 0, len(view.Commits))
	for _, commit := range view.Commits {
		if oid := strings.ToLower(strings.TrimSpace(commit.Oid)); oid != "" {
			shas = append(shas, oid)
		}
	}
	return shas, nil
}

// CommitRefs finds, for each SHA proof names, the commit a PR body may
// link it to:
//
//   - a commit of PR number, matched by its SHA or a prefix of it;
//   - else a commit on the remote-tracking base branch;
//   - else, for a commit whose message Polaris rewrote after the proof was
//     registered, the PR commit with the same tree.
//
// A SHA that is none of these, or unknown to the local repository, is left
// out: the body never links it.
func (c *Client) CommitRefs(ctx context.Context, number int, shas []string) (map[string]CommitRef, error) {
	pr, err := c.PRCommits(ctx, number)
	if err != nil {
		return nil, err
	}
	refs := make(map[string]CommitRef, len(shas))
	var prTrees map[string]string // tree -> newest PR commit with it
	base := c.remote() + "/" + c.base()
	for _, sha := range shas {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if !shortSHAPattern.MatchString(sha) {
			continue
		}
		if full, ok := prefixMatch(pr, sha); ok {
			refs[sha] = CommitRef{SHA: full, InPR: true}
			continue
		}
		full, err := c.revParse(ctx, sha+"^{commit}")
		if err != nil {
			continue
		}
		onBase, err := c.isAncestor(ctx, full, base)
		if err != nil {
			return nil, err
		}
		if onBase {
			refs[sha] = CommitRef{SHA: full}
			continue
		}
		if prTrees == nil {
			prTrees = c.commitTrees(ctx, pr)
		}
		if tree, err := c.revParse(ctx, full+"^{tree}"); err == nil {
			if rewritten, ok := prTrees[tree]; ok {
				refs[sha] = CommitRef{SHA: rewritten, InPR: true}
			}
		}
	}
	return refs, nil
}

// shortSHAPattern matches a commit SHA or a prefix of one long enough to
// name it.
var shortSHAPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func prefixMatch(shas []string, prefix string) (string, bool) {
	for _, sha := range shas {
		if strings.HasPrefix(sha, prefix) {
			return sha, true
		}
	}
	return "", false
}

func (c *Client) revParse(ctx context.Context, rev string) (string, error) {
	out, err := c.git(ctx, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// commitTrees maps the tree of each of shas to the newest commit with it.
// A commit the local repository lacks is skipped.
func (c *Client) commitTrees(ctx context.Context, shas []string) map[string]string {
	trees := map[string]string{}
	for _, sha := range shas {
		if tree, err := c.revParse(ctx, sha+"^{tree}"); err == nil {
			trees[tree] = sha
		}
	}
	return trees
}

// isAncestor reports whether commit is reachable from ref. A ref the local
// repository lacks has no ancestors.
func (c *Client) isAncestor(ctx context.Context, commit, ref string) (bool, error) {
	if _, err := c.revParse(ctx, ref+"^{commit}"); err != nil {
		return false, nil
	}
	_, err := c.git(ctx, "merge-base", "--is-ancestor", commit, ref)
	var cmdErr *CommandError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &cmdErr) && cmdErr.ExitCode == 1:
		return false, nil
	}
	return false, fmt.Errorf("check %s is on %s: %w", commit, ref, err)
}
