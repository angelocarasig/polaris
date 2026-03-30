package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// worktreesIgnoreRule is the .polaris/.gitignore entry that keeps worktrees
// out of git status.
const worktreesIgnoreRule = "worktrees/"

// ensureWorktreesIgnored makes sure the .polaris/.gitignore at path contains
// the worktrees/ rule, creating the file and its directory when missing. It is
// idempotent and never touches the project's root .gitignore.
func ensureWorktreesIgnored(path string) error {
	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if hasWorktreesRule(content) {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	line := worktreesIgnoreRule + "\n"
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		line = "\n" + line
	}
	if _, err := f.WriteString(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// hasWorktreesRule reports whether gitignore content already ignores the
// worktrees directory, in any of the equivalent spellings.
func hasWorktreesRule(content []byte) bool {
	for _, line := range strings.Split(string(content), "\n") {
		switch strings.TrimSpace(line) {
		case "worktrees", "worktrees/", "/worktrees", "/worktrees/":
			return true
		}
	}
	return false
}
