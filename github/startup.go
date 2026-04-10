package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
)

// MinGHVersion is the oldest gh with --attach on pr create, edit and comment.
var MinGHVersion = Version{Major: 2, Minor: 99}

// Version is a gh release version.
type Version struct {
	Major, Minor, Patch int
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Less reports whether v is older than other.
func (v Version) Less(other Version) bool {
	if v.Major != other.Major {
		return v.Major < other.Major
	}
	if v.Minor != other.Minor {
		return v.Minor < other.Minor
	}
	return v.Patch < other.Patch
}

// StartupCheck names one startup requirement.
type StartupCheck string

const (
	CheckVersion    StartupCheck = "gh_version"
	CheckAuth       StartupCheck = "gh_auth"
	CheckPermission StartupCheck = "repo_permission"
)

// StartupError is a fatal startup failure with the fix to show the user.
type StartupError struct {
	Check   StartupCheck
	Problem string
	Fix     string
	Err     error
}

func (e *StartupError) Error() string {
	return fmt.Sprintf("github startup check %s failed: %s; fix: %s", e.Check, e.Problem, e.Fix)
}

func (e *StartupError) Unwrap() error { return e.Err }

const ghAuthHost = "github.com"

// CheckStartup verifies gh is new enough, logged in to github.com, and has
// push rights on the repository in Dir. Every failure is a *StartupError.
func (c *Client) CheckStartup(ctx context.Context) error {
	if err := c.checkVersion(ctx); err != nil {
		return err
	}
	if err := c.checkAuth(ctx); err != nil {
		return err
	}
	return c.checkPermission(ctx)
}

var ghVersionPattern = regexp.MustCompile(`gh version (\d+)\.(\d+)\.(\d+)`)

func (c *Client) checkVersion(ctx context.Context) error {
	installFix := fmt.Sprintf("install gh %s or newer (brew install gh, or https://cli.github.com)", MinGHVersion)
	out, err := c.gh(ctx, "", "--version")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return &StartupError{Check: CheckVersion, Problem: fmt.Sprintf("%s not found", c.bin()), Fix: installFix, Err: err}
		}
		return &StartupError{Check: CheckVersion, Problem: "gh --version failed", Fix: installFix, Err: err}
	}
	version, err := parseGHVersion(out)
	if err != nil {
		return &StartupError{Check: CheckVersion, Problem: err.Error(), Fix: installFix, Err: err}
	}
	if version.Less(MinGHVersion) {
		return &StartupError{
			Check:   CheckVersion,
			Problem: fmt.Sprintf("gh %s is older than %s, which added --attach", version, MinGHVersion),
			Fix:     fmt.Sprintf("upgrade gh to %s or newer (brew upgrade gh)", MinGHVersion),
		}
	}
	return nil
}

func parseGHVersion(out []byte) (Version, error) {
	m := ghVersionPattern.FindSubmatch(out)
	if m == nil {
		return Version{}, fmt.Errorf("cannot read gh version from %q", string(out))
	}
	var parts [3]int
	for i := range parts {
		n, err := strconv.Atoi(string(m[i+1]))
		if err != nil {
			return Version{}, fmt.Errorf("cannot read gh version from %q: %w", string(out), err)
		}
		parts[i] = n
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, nil
}

func (c *Client) checkAuth(ctx context.Context) error {
	if _, err := c.gh(ctx, "", "auth", "status", "--hostname", ghAuthHost); err != nil {
		return &StartupError{
			Check:   CheckAuth,
			Problem: "gh is not logged in to " + ghAuthHost,
			Fix:     "run gh auth login",
			Err:     err,
		}
	}
	return nil
}

func (c *Client) checkPermission(ctx context.Context) error {
	out, err := c.gh(ctx, "", "repo", "view", "--json", "viewerPermission")
	if err != nil {
		return &StartupError{
			Check:   CheckPermission,
			Problem: "gh repo view failed; the project may have no GitHub remote",
			Fix:     fmt.Sprintf("add a GitHub remote named %s (git remote add %s <url>) and check gh auth status", c.remote(), c.remote()),
			Err:     err,
		}
	}
	var view struct {
		ViewerPermission string `json:"viewerPermission"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return &StartupError{
			Check:   CheckPermission,
			Problem: "cannot decode gh repo view output",
			Fix:     "upgrade gh, then retry",
			Err:     err,
		}
	}
	switch view.ViewerPermission {
	case "ADMIN", "MAINTAIN", "WRITE":
		return nil
	default:
		return &StartupError{
			Check:   CheckPermission,
			Problem: fmt.Sprintf("the gh account has %q permission on the repository; pushing needs WRITE", view.ViewerPermission),
			Fix:     "log in with gh auth login as an account with write access, or ask for write access",
		}
	}
}
