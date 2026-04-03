package migrate

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/internal/lockfile"
)

// InstanceLockRel is the Polaris instance lock, relative to the project root.
const InstanceLockRel = ".polaris/state/polaris.lock"

// LockInstance takes the Polaris instance lock for the duration of an apply,
// creating .polaris/state/ and the lock file as needed, so no loop can start
// while migrate moves files. It returns an error wrapping ErrLockHeld when
// another holder has the lock. Close the returned lock when done.
func LockInstance(root string) (*lockfile.Lock, error) {
	path := filepath.Join(root, filepath.FromSlash(InstanceLockRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	lock, err := lockfile.TryLock(path)
	var held *lockfile.AlreadyLockedError
	if errors.As(err, &held) {
		return nil, fmt.Errorf("%w: %s", ErrLockHeld, held)
	}
	return lock, err
}

// ScanProjectLocked is ScanProject for a caller that holds the instance lock
// from LockInstance: that lock is not reported as held.
func ScanProjectLocked(root string) (Scan, error) {
	sc, err := ScanProject(root)
	if err != nil {
		return Scan{}, err
	}
	held := sc.HeldLocks[:0:0]
	for _, rel := range sc.HeldLocks {
		if rel != InstanceLockRel {
			held = append(held, rel)
		}
	}
	sc.HeldLocks = held
	return sc, nil
}

// WorktreeMover relocates linked git worktrees. worktree.App implements it.
type WorktreeMover interface {
	// Move moves the worktree at the absolute path src to the absolute path
	// dest, keeping git's metadata consistent.
	Move(src, dest string) error
}

// Apply executes steps in order against the project at root. It stops at the
// first failing step; re-scanning and re-planning then picks up where it
// stopped. done, when non-nil, is called after each step succeeds.
func Apply(root string, steps []MigrationStep, mover WorktreeMover, done func(MigrationStep)) error {
	for i, step := range steps {
		if err := applyStep(root, step, mover); err != nil {
			return fmt.Errorf("step %d (%s): %w", i+1, strings.TrimSpace(step.String()), err)
		}
		if done != nil {
			done(step)
		}
	}
	return nil
}

func applyStep(root string, s MigrationStep, mover WorktreeMover) error {
	abs := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	switch s.Kind {
	case KindMove:
		return move(abs(s.From), abs(s.To))
	case KindMoveWorktree:
		return mover.Move(abs(s.From), abs(s.To))
	case KindWrite:
		return writeFile(abs(s.To), s.Content)
	case KindDeleteLine:
		return deleteLine(abs(s.From), s.Content)
	case KindRelink:
		return relink(abs(s.From), filepath.FromSlash(s.To))
	case KindDelete:
		if s.IfEmpty {
			return removeEmptyTree(abs(s.From))
		}
		return os.RemoveAll(abs(s.From))
	default:
		return fmt.Errorf("unknown step kind %q", s.Kind)
	}
}

func move(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("destination %s already exists", to)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// writeFile writes content to path atomically through a temp file in the
// same directory.
func writeFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func deleteLine(path, line string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(data), "\n")
	kept := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l) != line {
			kept = append(kept, l)
		}
	}
	return writeFile(path, strings.Join(kept, ""))
}

// relink points the symlink link at target. It creates the new link under a
// temporary name beside the old one and renames it over the old one, so link
// always exists: on failure the old link is left as it was.
func relink(link, target string) error {
	tmp, err := tempLinkName(link)
	if err != nil {
		return err
	}
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// tempLinkName returns an unused path beside link for a temporary symlink.
func tempLinkName(link string) (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	name := "." + filepath.Base(link) + "." + hex.EncodeToString(buf[:]) + ".tmp"
	return filepath.Join(filepath.Dir(link), name), nil
}

// removeEmptyTree removes dir and its subdirectories, failing without
// removing anything if any non-directory remains inside.
func removeEmptyTree(dir string) error {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(files) > 0 {
		return fmt.Errorf("%s is not empty: %s", dir, strings.Join(files, ", "))
	}
	return os.RemoveAll(dir)
}
