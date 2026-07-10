package startup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/internal/paths"
)

// scaffoldConfig is the .polaris/config.toml written on first run. It has no
// [skills] section: the skill paths default is applied by config parsing.
const scaffoldConfig = `mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
`

// scaffoldGitignore is the .polaris/.gitignore written on first run. It keeps
// runtime state and order worktrees out of git. The worktrees/ line matches
// the rule worktree creation ensures, so neither duplicates the other.
const scaffoldGitignore = `state/
worktrees/
`

// welcomeNextSteps follows the list of created paths on a project's first
// run, when its config.toml is new.
const welcomeNextSteps = `
Next steps:
  Point your coding agent at INSTALL.md to set up skills and config.
  Open the web UI at the configured address, or run "polaris status" for CLI.
`

// EnsureProjectStructure creates the minimum .polaris/ directory and file
// structure needed for polaris to run. Every check is idempotent:
// if-not-exists, create. It reports to w only what it created: a welcome
// with next steps when config.toml is new (a first run), otherwise one line
// naming the created paths. The runtime state/ directory is not reported:
// it is gitignored, so every fresh clone recreates it.
func EnsureProjectStructure(projectDir string, w io.Writer) error {
	layout := paths.New(projectDir)
	var created []string
	configCreated := false

	if _, err := ensureDir(layout.State); err != nil {
		return err
	}
	dirs := []struct {
		path  string
		label string
	}{
		{path: layout.Skills, label: ".polaris/skills/"},
		{path: layout.ProofFlows, label: ".polaris/proof/flows/"},
	}
	for _, dir := range dirs {
		made, err := ensureDir(dir.path)
		if err != nil {
			return err
		}
		if made {
			created = append(created, dir.label)
		}
	}

	files := []struct {
		path    string
		label   string
		content string
	}{
		{path: layout.Config, label: ".polaris/config.toml", content: scaffoldConfig},
		{path: layout.GitignoreFile, label: ".polaris/.gitignore", content: scaffoldGitignore},
	}
	for _, f := range files {
		if _, err := ensureDir(filepath.Dir(f.path)); err != nil {
			return err
		}
		made, err := ensureFile(f.path, f.content)
		if err != nil {
			return err
		}
		if made {
			created = append(created, f.label)
			configCreated = configCreated || f.path == layout.Config
		}
	}

	switch {
	case configCreated:
		fmt.Fprintf(w, "Polaris initialized.\n\nCreated %s.\n%s", joinPaths(created), welcomeNextSteps)
	case len(created) > 0:
		fmt.Fprintf(w, "Created %s.\n", joinPaths(created))
	}
	return nil
}

// joinPaths joins paths as an English list: "a", "a and b", "a, b and c".
func joinPaths(paths []string) string {
	switch len(paths) {
	case 0:
		return ""
	case 1:
		return paths[0]
	default:
		return strings.Join(paths[:len(paths)-1], ", ") + " and " + paths[len(paths)-1]
	}
}

func ensureDir(path string) (bool, error) {
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		return false, nil
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return false, fmt.Errorf("create directory %s: %w", path, err)
	}
	return true, nil
}

func ensureFile(path, content string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return false, fmt.Errorf("create file %s: %w", path, err)
	}
	return true, nil
}
