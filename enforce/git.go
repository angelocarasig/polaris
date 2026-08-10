package enforce

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// workingFiles reads the files in dir's working tree that keep matches:
// tracked files and untracked files git does not ignore, so work an agent
// has not committed yet still counts.
func workingFiles(ctx context.Context, dir string, keep func(string) bool) ([]sourceFile, error) {
	out, err := gitOutput(ctx, dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list working tree files in %s: %w", dir, err)
	}
	seen := map[string]bool{}
	var files []sourceFile
	for _, name := range splitNUL(out) {
		if seen[name] || !keep(name) {
			continue
		}
		seen[name] = true
		full := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(full)
		if errors.Is(err, os.ErrNotExist) {
			// Deleted in the working tree but still in the index.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		content, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		files = append(files, sourceFile{Path: name, Content: content})
	}
	return files, nil
}

// commitFiles reads the files at commit sha that keep matches, through one
// git cat-file process.
func commitFiles(ctx context.Context, dir, sha string, keep func(string) bool) ([]sourceFile, error) {
	out, err := gitOutput(ctx, dir, "ls-tree", "-r", "-z", "--name-only", sha)
	if err != nil {
		return nil, fmt.Errorf("list files at base commit %s: %w", shortSHA(sha), err)
	}
	var names []string
	for _, name := range splitNUL(out) {
		// cat-file --batch reads one object name per line.
		if keep(name) && !strings.Contains(name, "\n") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}

	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start git cat-file: %w", err)
	}
	go func() {
		defer stdin.Close()
		for _, name := range names {
			if _, err := io.WriteString(stdin, sha+":"+name+"\n"); err != nil {
				return
			}
		}
	}()

	files, readErr := readBatch(bufio.NewReader(stdout), names)
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, fmt.Errorf("read files at base commit %s: %w", shortSHA(sha), readErr)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("git cat-file at base commit %s: %w: %s", shortSHA(sha), waitErr, strings.TrimSpace(stderr.String()))
	}
	return files, nil
}

// readBatch reads one git cat-file --batch answer per name, in order.
func readBatch(r *bufio.Reader, names []string) ([]sourceFile, error) {
	files := make([]sourceFile, 0, len(names))
	for _, name := range names {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			// "<name> missing": a submodule or an unreadable entry.
			continue
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("%s: object size %q: %w", name, fields[2], err)
		}
		content := make([]byte, size+1) // the object, then a newline
		if _, err := io.ReadFull(r, content); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if fields[1] == "blob" {
			files = append(files, sourceFile{Path: name, Content: content[:size]})
		}
	}
	return files, nil
}

func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return out, nil
}

func splitNUL(out []byte) []string {
	var names []string
	for _, part := range bytes.Split(out, []byte{0}) {
		if len(part) > 0 {
			names = append(names, string(part))
		}
	}
	return names
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
