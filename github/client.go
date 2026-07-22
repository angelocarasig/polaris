// Package github is Polaris's typed boundary to GitHub. It shells out to the
// gh CLI and git, validates their output, and returns typed values.
//
// Go never merges: the land agent does. This package only pushes, manages the
// PR's lifecycle up to review, and reads PR state back.
package github

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const (
	defaultBin    = "gh"
	defaultRemote = "origin"
	defaultBase   = "main"
	gitBin        = "git"
)

// ErrRemoteRefNotFound is returned by RemoteHead when the remote has no such branch.
var ErrRemoteRefNotFound = errors.New("remote branch not found")

// Client runs gh and git in Dir. The zero value of each field has a default.
type Client struct {
	Bin    string   // gh executable; "gh" when empty
	Dir    string   // repository checkout gh and git run in
	Env    []string // extra KEY=VALUE entries appended to the process environment
	Remote string   // git remote; "origin" when empty
	Base   string   // PR base branch; "main" when empty
	// Repo is the GitHub repository as owner/repo, derived from Remote's URL
	// with RepoFromRemoteURL. When set, every gh call names it explicitly;
	// when empty, gh resolves the repository from the checkout.
	Repo string
}

// CommandError is a gh or git invocation that exited unsuccessfully.
type CommandError struct {
	Args     []string // full argv, program first
	ExitCode int      // -1 when the process did not run
	Stdout   string
	Stderr   string
	Err      error
}

func (e *CommandError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("%s: exit %d: %s", strings.Join(e.Args, " "), e.ExitCode, msg)
}

func (e *CommandError) Unwrap() error { return e.Err }

// httpStatus reports whether gh printed "(HTTP <code>)" for a failed API call.
func (e *CommandError) httpStatus(code int) bool {
	return strings.Contains(e.Stderr, fmt.Sprintf("(HTTP %d)", code))
}

func (c *Client) bin() string    { return orDefault(c.Bin, defaultBin) }
func (c *Client) remote() string { return orDefault(c.Remote, defaultRemote) }
func (c *Client) base() string   { return orDefault(c.Base, defaultBase) }

// Repository returns the owner/repo every gh call is pinned to, or "" when
// the client resolves the repository from the checkout.
func (c *Client) Repository() string { return strings.TrimSpace(c.Repo) }

func orDefault(value, fallback string) string {
	if v := strings.TrimSpace(value); v != "" {
		return v
	}
	return fallback
}

func (c *Client) gh(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	return c.run(ctx, stdin, c.bin(), c.withRepo(args)...)
}

// repoPlaceholder is gh api's stand-in for the current repository.
const repoPlaceholder = "{owner}/{repo}"

// withRepo pins a gh invocation to c.Repo, so gh never guesses the
// repository from the checkout's remotes: with several remotes and prompts
// disabled, that guess can fail or pick the wrong one. pr subcommands get
// --repo, repo view gets the repository as its argument, and api endpoints
// have {owner}/{repo} replaced. With no Repo, args are unchanged.
func (c *Client) withRepo(args []string) []string {
	repo := strings.TrimSpace(c.Repo)
	if repo == "" || len(args) == 0 {
		return args
	}
	switch args[0] {
	case "pr":
		return append(append([]string(nil), args...), "--repo", repo)
	case "repo":
		if len(args) >= 2 && args[1] == "view" {
			return append([]string{"repo", "view", repo}, args[2:]...)
		}
	case "api":
		out := make([]string, len(args))
		for i, arg := range args {
			out[i] = strings.ReplaceAll(arg, repoPlaceholder, repo)
		}
		return out
	}
	return args
}

func (c *Client) git(ctx context.Context, args ...string) ([]byte, error) {
	return c.run(ctx, "", gitBin, args...)
}

func (c *Client) run(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	// Never let gh or git block on a prompt or pager.
	cmd.Env = append(cmd.Env, "GH_PROMPT_DISABLED=1", "GH_PAGER=", "GIT_TERMINAL_PROMPT=0")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		return stdout.Bytes(), &CommandError{
			Args:     append([]string{name}, args...),
			ExitCode: exitCode,
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			Err:      err,
		}
	}
	return stdout.Bytes(), nil
}

// Push force-pushes branch to the remote, refusing if the remote moved since
// the last fetch. The lease is the remote-tracking ref, which pushes from
// this repository move (Polaris itself fetches only the base branch), so it
// is normally the head last pushed from here. That lets a branch
// whose commit messages Polaris rewrote replace its old head, while a push
// made from anywhere else is never overwritten.
func (c *Client) Push(ctx context.Context, branch string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	_, err := c.git(ctx, "push", "--force-with-lease", c.remote(), branch)
	return err
}

// CreatePR opens a pull request from in.Branch into the client's base.
//
// gh exits non-zero when some attachments fail to upload but still creates
// the PR and prints its URL. In that case CreatePR returns the PRRef together
// with the error, so callers can record the PR instead of creating a duplicate.
func (c *Client) CreatePR(ctx context.Context, in CreatePRInput) (PRRef, error) {
	if err := validateBranch(in.Branch); err != nil {
		return PRRef{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return PRRef{}, errors.New("create PR: title is empty")
	}
	if strings.TrimSpace(in.BodyFile) == "" {
		return PRRef{}, errors.New("create PR: body file is empty")
	}
	args := []string{
		"pr", "create",
		"--head", in.Branch,
		"--base", c.base(),
		"--title", in.Title,
		"--body-file", in.BodyFile,
	}
	if in.Draft {
		args = append(args, "--draft")
	}
	attachArgs, err := attachmentArgs(in.Attachments)
	if err != nil {
		return PRRef{}, err
	}
	args = append(args, attachArgs...)

	out, runErr := c.gh(ctx, "", args...)
	ref, parseErr := parsePRURL(out)
	switch {
	case runErr != nil && parseErr == nil:
		return ref, fmt.Errorf("create PR %s: %w", ref.URL, runErr)
	case runErr != nil:
		return PRRef{}, runErr
	case parseErr != nil:
		return PRRef{}, fmt.Errorf("create PR: %w", parseErr)
	}
	return ref, nil
}

// EditPR replaces the PR body and/or appends attachments. Draft state is not
// editable here: gh pr edit has no --draft flag; use MarkReady or MarkDraft.
func (c *Client) EditPR(ctx context.Context, number int, bodyFile string, attachments []Attachment) error {
	if err := validateNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(bodyFile) == "" && len(attachments) == 0 {
		return errors.New("edit PR: nothing to change (no body file and no attachments)")
	}
	args := []string{"pr", "edit", strconv.Itoa(number)}
	if strings.TrimSpace(bodyFile) != "" {
		args = append(args, "--body-file", bodyFile)
	}
	attachArgs, err := attachmentArgs(attachments)
	if err != nil {
		return err
	}
	args = append(args, attachArgs...)
	_, err = c.gh(ctx, "", args...)
	return err
}

// MarkReady takes a draft PR out of draft.
func (c *Client) MarkReady(ctx context.Context, number int) error {
	if err := validateNumber(number); err != nil {
		return err
	}
	_, err := c.gh(ctx, "", "pr", "ready", strconv.Itoa(number))
	return err
}

// MarkDraft converts a PR back to draft.
func (c *Client) MarkDraft(ctx context.Context, number int) error {
	if err := validateNumber(number); err != nil {
		return err
	}
	_, err := c.gh(ctx, "", "pr", "ready", strconv.Itoa(number), "--undo")
	return err
}

// ClosePR closes a PR without merging. It leaves the branch in place.
func (c *Client) ClosePR(ctx context.Context, number int) error {
	if err := validateNumber(number); err != nil {
		return err
	}
	_, err := c.gh(ctx, "", "pr", "close", strconv.Itoa(number))
	return err
}

// CommentPR posts a conversation comment. The body goes through stdin so it
// is never parsed as a flag.
func (c *Client) CommentPR(ctx context.Context, number int, body string) error {
	if err := validateNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("comment PR: body is empty")
	}
	_, err := c.gh(ctx, body, "pr", "comment", strconv.Itoa(number), "--body-file", "-")
	return err
}

const viewFields = "number,url,state,isDraft,headRefName,headRefOid,baseRefName,mergeCommit,mergedAt,closedAt,reviews,comments,files"

// ViewPR reads a PR's state, reviews, conversation comments and files.
func (c *Client) ViewPR(ctx context.Context, number int) (PRState, error) {
	if err := validateNumber(number); err != nil {
		return PRState{}, err
	}
	out, err := c.gh(ctx, "", "pr", "view", strconv.Itoa(number), "--json", viewFields)
	if err != nil {
		return PRState{}, err
	}
	var view ghPRView
	if err := json.Unmarshal(out, &view); err != nil {
		return PRState{}, fmt.Errorf("decode gh pr view %d: %w", number, err)
	}
	state, err := view.toState()
	if err != nil {
		return PRState{}, fmt.Errorf("gh pr view %d: %w", number, err)
	}
	return state, nil
}

// PRBody reads a PR's description as GitHub stores it. After an upload
// with --attach it holds the attachments' GitHub URLs in place of the local
// paths the body file referenced.
func (c *Client) PRBody(ctx context.Context, number int) (string, error) {
	if err := validateNumber(number); err != nil {
		return "", err
	}
	out, err := c.gh(ctx, "", "pr", "view", strconv.Itoa(number), "--json", "body")
	if err != nil {
		return "", err
	}
	var view struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return "", fmt.Errorf("decode gh pr view %d body: %w", number, err)
	}
	return view.Body, nil
}

// LineComments lists review comments attached to file lines. gh pr view does
// not return these, so they come from the REST API.
func (c *Client) LineComments(ctx context.Context, number int) ([]LineComment, error) {
	if err := validateNumber(number); err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", number)
	out, err := c.gh(ctx, "", "api", endpoint, "--paginate")
	if err != nil {
		return nil, err
	}
	// --paginate without --slurp prints one JSON array per page, back to back.
	comments := make([]LineComment, 0)
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var page []ghLineComment
		if err := dec.Decode(&page); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode line comments for PR %d: %w", number, err)
		}
		for _, raw := range page {
			comment := LineComment{
				ID:        raw.ID,
				Body:      raw.Body,
				Path:      raw.Path,
				CreatedAt: raw.CreatedAt,
				Author:    raw.User.Login,
			}
			if raw.Line != nil {
				comment.Line = *raw.Line
			}
			comments = append(comments, comment)
		}
	}
	return comments, nil
}

// PRForBranch finds the most recent PR, in any state, whose head is branch.
// found is false when there is none.
func (c *Client) PRForBranch(ctx context.Context, branch string) (summary PRSummary, found bool, err error) {
	if err := validateBranch(branch); err != nil {
		return PRSummary{}, false, err
	}
	out, err := c.gh(ctx, "",
		"pr", "list",
		"--head", branch,
		"--state", "all",
		"--json", "number,url,state,headRefOid,isDraft",
		"--limit", "1",
	)
	if err != nil {
		return PRSummary{}, false, err
	}
	var items []ghPRListItem
	if err := json.Unmarshal(out, &items); err != nil {
		return PRSummary{}, false, fmt.Errorf("decode gh pr list for %s: %w", branch, err)
	}
	if len(items) == 0 {
		return PRSummary{}, false, nil
	}
	item := items[0]
	status, err := parsePRStatus(item.State)
	if err != nil {
		return PRSummary{}, false, fmt.Errorf("gh pr list for %s: %w", branch, err)
	}
	if err := validateNumber(item.Number); err != nil {
		return PRSummary{}, false, fmt.Errorf("gh pr list for %s: %w", branch, err)
	}
	return PRSummary{
		Number:  item.Number,
		URL:     item.URL,
		State:   status,
		HeadSHA: item.HeadRefOid,
		Draft:   item.IsDraft,
	}, true, nil
}

// DeleteRemoteBranch deletes branch on GitHub. A branch that is already gone
// (GitHub answers 422) counts as success, so the call is idempotent.
func (c *Client) DeleteRemoteBranch(ctx context.Context, branch string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	_, err := c.gh(ctx, "", "api", "-X", "DELETE", "repos/{owner}/{repo}/git/refs/heads/"+branch)
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && cmdErr.httpStatus(422) {
		return nil
	}
	return err
}

// PushLease force-pushes a rewritten branch, but only if the remote branch
// is still at expect; an empty expect requires the remote to have no such
// branch. Unlike Push, the lease names its commit, so it holds even when
// the remote-tracking ref was updated by a fetch.
func (c *Client) PushLease(ctx context.Context, branch, expect string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	expect = strings.TrimSpace(expect)
	if expect != "" && !shaPattern.MatchString(expect) {
		return fmt.Errorf("lease commit %q is not a SHA", expect)
	}
	_, err := c.git(ctx, "push", "--force-with-lease="+branch+":"+expect, c.remote(), branch)
	return err
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Fetch fetches base from the remote, updating its remote-tracking branch
// and bringing its commits into the local repository.
func (c *Client) Fetch(ctx context.Context, base string) error {
	base = orDefault(base, c.base())
	if err := validateBranch(base); err != nil {
		return err
	}
	_, err := c.git(ctx, "fetch", "--no-tags", c.remote(), base)
	return err
}

// RemoteHead returns the SHA of base on the remote. It returns
// ErrRemoteRefNotFound when the remote has no such branch.
func (c *Client) RemoteHead(ctx context.Context, base string) (string, error) {
	base = orDefault(base, c.base())
	if err := validateBranch(base); err != nil {
		return "", err
	}
	ref := "refs/heads/" + base
	out, err := c.git(ctx, "ls-remote", c.remote(), ref)
	if err != nil {
		return "", err
	}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && fields[1] == ref {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("%s on %s: %w", ref, c.remote(), ErrRemoteRefNotFound)
}

var prURLPattern = regexp.MustCompile(`https://\S+/pull/(\d+)`)

// parsePRURL finds the PR URL gh prints on stdout; the last match wins.
func parsePRURL(out []byte) (PRRef, error) {
	matches := prURLPattern.FindAllSubmatch(out, -1)
	if len(matches) == 0 {
		return PRRef{}, fmt.Errorf("no pull request URL in gh output %q", strings.TrimSpace(string(out)))
	}
	last := matches[len(matches)-1]
	number, err := strconv.Atoi(string(last[1]))
	if err != nil || number <= 0 {
		return PRRef{}, fmt.Errorf("invalid pull request number in %q", last[0])
	}
	return PRRef{Number: number, URL: string(last[0])}, nil
}

func attachmentArgs(attachments []Attachment) ([]string, error) {
	args := make([]string, 0, 2*len(attachments))
	for _, a := range attachments {
		value, err := a.flagValue()
		if err != nil {
			return nil, err
		}
		args = append(args, "--attach", value)
	}
	return args, nil
}

func validateNumber(number int) error {
	if number <= 0 {
		return fmt.Errorf("pull request number %d is invalid", number)
	}
	return nil
}

func validateBranch(branch string) error {
	switch {
	case strings.TrimSpace(branch) == "":
		return errors.New("branch name is empty")
	case strings.HasPrefix(branch, "-"):
		return fmt.Errorf("branch name %q starts with '-'", branch)
	case strings.ContainsAny(branch, " \t\n"):
		return fmt.Errorf("branch name %q contains whitespace", branch)
	case strings.Contains(branch, ".."):
		// git refuses ".." in ref names, and DeleteRemoteBranch puts the
		// name in an API path.
		return fmt.Errorf("branch name %q contains '..'", branch)
	}
	return nil
}
