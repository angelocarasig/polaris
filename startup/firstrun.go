package startup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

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

// EnsureProjectStructure creates the minimum .polaris/ directory and file
// structure needed for polaris to run. Every check is idempotent:
// if-not-exists, create. When anything is created, a welcome message is
// printed to w.
func EnsureProjectStructure(projectDir string, w io.Writer) error {
	var created bool
	layout := paths.New(projectDir)

	dirs := []string{
		layout.State,
		layout.Skills,
		layout.ProofFlows,
	}
	for _, dir := range dirs {
		made, err := ensureDir(dir)
		if err != nil {
			return err
		}
		created = created || made
	}

	files := []struct {
		path    string
		content string
	}{
		{path: layout.Config, content: scaffoldConfig},
		{path: layout.GitignoreFile, content: scaffoldGitignore},
	}

	for _, f := range files {
		dir := filepath.Dir(f.path)
		if _, err := ensureDir(dir); err != nil {
			return err
		}
		made, err := ensureFile(f.path, f.content)
		if err != nil {
			return err
		}
		created = created || made
	}

	if created {
		fmt.Fprint(w, `Polaris initialized.

Created .polaris/ with config.toml, .gitignore, skills/ and proof/flows/.

Next steps:
  Point your coding agent at INSTALL.md to set up skills and config.
  Open the web UI at the configured address, or run "polaris status" for CLI.
`)
	}

	return nil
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
