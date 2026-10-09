package main

import (
	"os/exec"
	"path/filepath"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/metrics"
	"github.com/angelocarasig/polaris/skill"
)

// metricsGitHubTTL is how long the dashboard reuses GitHub's merged-PR list.
const metricsGitHubTTL = 10 * time.Minute

// newMetricsSource is the dashboard's trust metrics for the project in dir:
// its base branch, read from the remote's copy when the checkout has one
// (merges land there first), the loop's state and sessions, the audit
// skill's comment check, and GitHub when delivery is on.
func newMetricsSource(dir string, layout paths.Layout, cfg config.Config, gh *github.Client) *metrics.Source {
	src := &metrics.Source{
		RepoDir:    dir,
		Ref:        cfg.GitHub.Base,
		RuntimeDir: layout.State,
		Ratchet:    cfg.Enforce.Ratchet,
		GitHubTTL:  metricsGitHubTTL,
	}
	remote := cfg.GitHub.Remote + "/" + cfg.GitHub.Base
	if exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote).Run() == nil {
		src.Ref = remote
	}
	if audit, err := (skill.Resolver{SearchPaths: cfg.Skills.Paths}).Resolve("audit"); err == nil {
		src.CommentScript = filepath.Join(audit.Path, "scripts", "comments.sh")
	}
	if gh != nil {
		src.GitHub = gh
	}
	return src
}
