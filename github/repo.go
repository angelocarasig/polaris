package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// githubHost is the only host delivery supports; GitHub Enterprise Server is
// out of scope.
const githubHost = "github.com"

// ErrNoRemote is returned by RemoteURL when Dir has no remote of that name,
// or is not a git checkout at all, so it can have none.
var ErrNoRemote = errors.New("git remote not found")

// ErrNotGitHubRemote is returned by RepoFromRemoteURL for a URL that does
// not name a github.com repository.
var ErrNotGitHubRemote = errors.New("remote is not a github.com repository")

// RemoteURL returns the fetch URL of the client's remote in Dir. It returns
// ErrNoRemote when there is no such remote; any other failure (a timeout,
// git missing) is returned as is. The URL may hold credentials: show it only
// through RedactRemoteURL.
func (c *Client) RemoteURL(ctx context.Context) (string, error) {
	out, err := c.git(ctx, "remote", "get-url", c.remote())
	if err != nil {
		var cmdErr *CommandError
		if errors.As(err, &cmdErr) && isNoRemote(cmdErr.Stderr) {
			return "", fmt.Errorf("%s: %w", c.remote(), ErrNoRemote)
		}
		return "", err
	}
	remoteURL := strings.TrimSpace(string(out))
	if remoteURL == "" {
		return "", fmt.Errorf("%s has no URL: %w", c.remote(), ErrNoRemote)
	}
	return remoteURL, nil
}

// isNoRemote reports whether git's stderr says the remote does not exist.
// Outside a checkout there is no remote either.
func isNoRemote(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "no such remote") || strings.Contains(lower, "not a git repository")
}

// RedactRemoteURL returns remoteURL without its userinfo (user:password@),
// so a token embedded in a remote URL never reaches an error or a log.
func RedactRemoteURL(remoteURL string) string {
	raw := strings.TrimSpace(remoteURL)
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			u.User = nil
			return u.String()
		}
		// Unparseable: drop everything between the scheme and the last '@'
		// before the path.
		scheme, rest, _ := strings.Cut(raw, "://")
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		return scheme + "://" + rest
	}
	// scp-like [user[:password]@]host:path: drop up to the last '@' before
	// the path's first '/'.
	head := raw
	if slash := strings.Index(raw, "/"); slash >= 0 {
		head = raw[:slash]
	}
	if at := strings.LastIndex(head, "@"); at >= 0 {
		return raw[at+1:]
	}
	return raw
}

// RepoFromRemoteURL returns owner/repo for a github.com remote URL in any of
// git's forms: https://github.com/o/r(.git), ssh://git@github.com/o/r.git,
// git@github.com:o/r.git or git://github.com/o/r.git. Any other URL is
// ErrNotGitHubRemote. Errors quote the URL redacted.
func RepoFromRemoteURL(remoteURL string) (string, error) {
	raw := strings.TrimSpace(remoteURL)
	shown := RedactRemoteURL(raw)
	host, path, ok := splitRemoteURL(raw)
	if !ok {
		return "", fmt.Errorf("remote URL %q is not a recognised git URL: %w", shown, ErrNotGitHubRemote)
	}
	host = strings.ToLower(host)
	if host != githubHost && host != "www."+githubHost {
		return "", fmt.Errorf("remote URL %q is not on %s: %w", shown, githubHost, ErrNotGitHubRemote)
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("remote URL %q does not name an owner/repo: %w", shown, ErrNotGitHubRemote)
	}
	return parts[0] + "/" + parts[1], nil
}

// RepoWebURL returns the web address of repo, an owner/repo on github.com,
// or "" when repo is empty.
func RepoWebURL(repo string) string {
	if repo == "" {
		return ""
	}
	return "https://" + githubHost + "/" + repo
}

// splitRemoteURL returns a remote URL's host and path. It accepts URLs with
// a scheme and scp-like user@host:path addresses.
func splitRemoteURL(raw string) (host, path string, ok bool) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", "", false
		}
		return u.Hostname(), u.Path, true
	}
	// scp-like syntax: [user@]host:path. A colon before any slash marks it.
	colon := strings.Index(raw, ":")
	if colon <= 0 || strings.Contains(raw[:colon], "/") {
		return "", "", false
	}
	host = raw[:colon]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	return host, raw[colon+1:], host != ""
}
