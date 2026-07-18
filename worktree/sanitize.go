package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/angelocarasig/polaris/internal/commitmsg"
)

// SanitizeResult is the outcome of SanitizeMessages.
type SanitizeResult struct {
	// Before and Head are the branch head before and after. They are equal
	// when no commit needed rewriting.
	Before string
	Head   string
	// Rewritten counts the commits whose message changed.
	Rewritten int
	// Flagged lists commits whose remaining first line still mentions AI.
	// Their messages are not changed further: wording is the agent's job.
	Flagged []FlaggedCommit
}

// FlaggedCommit is a commit whose sanitized message still mentions AI.
type FlaggedCommit struct {
	SHA      string
	Subject  string
	Mentions []string
}

// ErrBranchMismatch is returned by SanitizeMessages when the worktree has a
// different branch checked out than the one it was asked to rewrite.
var ErrBranchMismatch = errors.New("worktree has a different branch checked out")

// SanitizeMessages rewrites the messages of the commits on branch that are
// not reachable from any of exclude (commits or refs that do not resolve
// are skipped), so each is its first line with no
// attribution trailers: see commitmsg.Sanitize. Only messages change: each
// new commit keeps its tree, author and committer, and a commit that is
// already clean, with unchanged parents, keeps its SHA, so running it again
// changes nothing. Signatures are dropped from rewritten commits, since they
// no longer verify.
//
// The rewrite uses plumbing (cat-file, hash-object) and moves the branch
// with update-ref, only if it is still at the head the rewrite started
// from. It fails, changing nothing, when the worktree has no branch checked
// out, has a branch other than branch checked out (ErrBranchMismatch), the
// branch moved during the rewrite, or the rewritten head's tree differs
// from the original's.
func (a *App) SanitizeMessages(name, branch string, exclude ...string) (SanitizeResult, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: branch name empty", name)
	}
	wtPath, err := a.existingWorktreePath(name)
	if err != nil {
		return SanitizeResult{}, err
	}
	git := func(stdin []byte, args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"-C", wtPath}, args...)...)
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
	line := func(args ...string) (string, error) {
		out, err := git(nil, args...)
		return strings.TrimSpace(string(out)), err
	}

	ref, err := line("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: no branch checked out: %w", name, err)
	}
	if want := "refs/heads/" + branch; ref != want {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: %w: %s, not %s", name, ErrBranchMismatch, ref, want)
	}
	before, err := line("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: read head: %w", name, err)
	}
	result := SanitizeResult{Before: before, Head: before}

	args := []string{"rev-list", "--reverse", "--topo-order", "--parents", before}
	var nots []string
	for _, ex := range exclude {
		ex = strings.TrimSpace(ex)
		if ex == "" || strings.HasPrefix(ex, "-") {
			continue
		}
		sha, err := line("rev-parse", "--verify", "--quiet", ex+"^{commit}")
		if err != nil || sha == "" {
			continue
		}
		nots = append(nots, sha)
	}
	if len(nots) > 0 {
		args = append(append(args, "--not"), nots...)
	}
	list, err := line(args...)
	if err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: list commits: %w", name, err)
	}

	mapped := map[string]string{}
	for _, entry := range strings.Split(list, "\n") {
		fields := strings.Fields(entry)
		if len(fields) == 0 {
			continue
		}
		sha, parents := fields[0], fields[1:]
		raw, err := git(nil, "cat-file", "commit", sha)
		if err != nil {
			return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: read commit %s: %w", name, sha, err)
		}
		headers, message := splitCommit(raw)
		subject := commitmsg.Sanitize(message)
		parentsMoved := false
		for i, parent := range parents {
			if next, ok := mapped[parent]; ok && next != parent {
				parents[i] = next
				parentsMoved = true
			}
		}
		next := sha
		if parentsMoved || !commitmsg.Clean(message) {
			object := rebuildCommit(headers, parents, subject)
			out, err := git(object, "hash-object", "-t", "commit", "-w", "--stdin")
			if err != nil {
				return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: write commit for %s: %w", name, sha, err)
			}
			next = strings.TrimSpace(string(out))
			if !commitSHA.MatchString(next) {
				return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: hash-object answered %q for %s", name, next, sha)
			}
			if !commitmsg.Clean(message) {
				result.Rewritten++
			}
		}
		mapped[sha] = next
		if found := commitmsg.Mentions(subject); len(found) > 0 {
			result.Flagged = append(result.Flagged, FlaggedCommit{SHA: next, Subject: subject, Mentions: found})
		}
	}

	head := before
	if next, ok := mapped[before]; ok {
		head = next
	}
	if head == before {
		return result, nil
	}
	oldTree, err := line("rev-parse", before+"^{tree}")
	if err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: read tree: %w", name, err)
	}
	newTree, err := line("rev-parse", head+"^{tree}")
	if err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: read rewritten tree: %w", name, err)
	}
	if oldTree != newTree {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: rewritten tree %s differs from %s", name, newTree, oldTree)
	}
	if a.beforeUpdateRef != nil {
		a.beforeUpdateRef()
	}
	if _, err := git(nil, "update-ref", "-m", "polaris: sanitize commit messages", ref, head, before); err != nil {
		return SanitizeResult{}, fmt.Errorf("sanitize worktree %s: move %s: %w", name, ref, err)
	}
	result.Head = head
	return result, nil
}

// splitCommit splits a raw commit object into its header lines (with
// continuation lines kept on their header) and its message.
func splitCommit(raw []byte) (headers []string, message string) {
	text := string(raw)
	head, msg, _ := strings.Cut(text, "\n\n")
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, " ") && len(headers) > 0 {
			headers[len(headers)-1] += "\n" + l
			continue
		}
		headers = append(headers, l)
	}
	return headers, msg
}

// rebuildCommit writes a commit object with headers' tree, author,
// committer and other headers, parents in place of the parent headers, no
// signature, and message as its only line.
func rebuildCommit(headers, parents []string, message string) []byte {
	var b strings.Builder
	parentsWritten := false
	writeParents := func() {
		if parentsWritten {
			return
		}
		parentsWritten = true
		for _, p := range parents {
			b.WriteString("parent " + p + "\n")
		}
	}
	for _, h := range headers {
		key, _, _ := strings.Cut(h, " ")
		switch key {
		case "tree":
			b.WriteString(h + "\n")
			writeParents()
		case "parent":
			writeParents()
		case "gpgsig", "gpgsig-sha256":
			// A signature covers the old message.
		default:
			writeParents()
			b.WriteString(h + "\n")
		}
	}
	writeParents()
	b.WriteString("\n" + message + "\n")
	return []byte(b.String())
}
