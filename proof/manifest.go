// Package proof stores the evidence an order's agents register for review:
// demo videos, screenshots, test results, performance measurements, docs
// summaries and quality notes.
//
// Each order has one directory, paths.Layout.ProofState(order), holding the
// copied media and a manifest.json that lists every item. The manifest drives
// the PR body, the review UI and the out-of-date proof check. Writers append
// under an advisory file lock, so concurrent agent calls never lose an item.
package proof

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/lockfile"
)

// Kind classifies a proof item.
type Kind string

// Proof item kinds.
const (
	KindVideo      Kind = "video"
	KindScreenshot Kind = "screenshot"
	KindTests      Kind = "tests"
	KindPerf       Kind = "perf"
	KindDocs       Kind = "docs"
	KindQuality    Kind = "quality"
)

// Kinds lists every valid kind, in display order.
var Kinds = []Kind{KindVideo, KindScreenshot, KindTests, KindPerf, KindDocs, KindQuality}

// ParseKind returns the Kind named by s, or an error listing the valid kinds.
func ParseKind(s string) (Kind, error) {
	for _, k := range Kinds {
		if string(k) == s {
			return k, nil
		}
	}
	names := make([]string, len(Kinds))
	for i, k := range Kinds {
		names[i] = string(k)
	}
	return "", fmt.Errorf("invalid proof kind %q: want one of %s", s, strings.Join(names, ", "))
}

const (
	// ManifestFile is the manifest's name inside an order's proof directory.
	ManifestFile = "manifest.json"
	// lockFile serializes manifest writers. It sits beside the manifest.
	lockFile = ".manifest.lock"
	// MaxMediaBytes caps video and screenshot files. GitHub attachments and
	// the review UI both stay responsive below this size.
	MaxMediaBytes = 10 << 20
)

// lockTimeout bounds how long Add waits for another writer. A var so tests
// can shorten it.
var lockTimeout = 5 * time.Second

// lockRetryInterval is the pause between lock attempts.
const lockRetryInterval = 25 * time.Millisecond

// ErrLockTimeout reports that another writer held the manifest lock for the
// whole of lockTimeout.
var ErrLockTimeout = errors.New("timed out waiting for proof manifest lock")

// Manifest lists an order's proof items in the order they were added.
type Manifest struct {
	OrderID string      `json:"order_id"`
	Items   []ProofItem `json:"items"`
}

// ProofItem is one piece of registered proof.
//
// Meta schemas read by the UI and the PR body:
//   - screenshot: ShotMeta, {screen, group, side | step, result, note,
//     commit, section}, all optional together
//   - tests: {passed, failed, skipped, duration_s, coverage_pct,
//     coverage_delta_pct?, failures: [{name, message, file, line}]}, and
//     TestsRow, {group, name, check, note}
//   - perf: PerfMeta, {base_sha, statistic, regressions, metrics: [{name,
//     label, unit, better, runs, threshold_pct, base_runs, head_runs, base,
//     head, base_iqr, head_iqr, base_range, head_range, change_pct,
//     verdict}]}; Add fills change_pct, verdict and regressions
//   - docs: {files: [{path, summary}]}
//   - any kind: dirty (true when the worktree had uncommitted changes)
type ProofItem struct {
	ID      string `json:"id"`
	Kind    Kind   `json:"kind"`
	Title   string `json:"title"`
	Caption string `json:"caption,omitempty"`
	// File is the copied media's name inside the proof directory,
	// <ID><ext>, so names never collide.
	File string `json:"file"`
	// SHA is the worktree's HEAD commit when the proof was registered.
	SHA       string         `json:"sha"`
	Stage     string         `json:"stage,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	Meta      map[string]any `json:"meta,omitempty"`
	// AgentID and SessionID name the agent and the session that registered
	// the item; empty for proof registered outside an agent session.
	AgentID   string `json:"agent_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// ValidateSource checks that path is a regular file acceptable for kind:
// videos and screenshots must fit MaxMediaBytes, and docs, quality and perf
// items must be markdown files.
func ValidateSource(kind Kind, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("proof file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("proof file %s: not a regular file", path)
	}
	switch kind {
	case KindVideo:
		if info.Size() > MaxMediaBytes {
			return fmt.Errorf("video %s is %s, over the %s limit; compress it first, e.g.\n"+
				"  ffmpeg -i %s -vf \"scale=600:-2,fps=24\" -c:v libx264 -crf 28 -preset slow -pix_fmt yuv420p -movflags +faststart -an demo.mp4\n"+
				"(retry with -crf 32 if it is still too large)",
				path, formatMB(info.Size()), formatMB(MaxMediaBytes), filepath.Base(path))
		}
	case KindScreenshot:
		if info.Size() > MaxMediaBytes {
			return fmt.Errorf("screenshot %s is %s, over the %s limit; shrink it first, e.g.\n"+
				"  ffmpeg -i %s -vf \"scale=1200:-2\" screenshot.png",
				path, formatMB(info.Size()), formatMB(MaxMediaBytes), filepath.Base(path))
		}
	case KindDocs, KindQuality, KindPerf:
		switch strings.ToLower(filepath.Ext(path)) {
		case ".md", ".markdown":
		default:
			return fmt.Errorf("%s proof must be a markdown file (.md), got %s", kind, path)
		}
	}
	return nil
}

func formatMB(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// AddRequest describes one item to append to an order's manifest.
type AddRequest struct {
	// Dir is the order's proof directory, paths.Layout.ProofState(order).
	Dir     string
	OrderID string
	// Source is the absolute path of the file to copy in.
	Source  string
	Kind    Kind
	Title   string
	Caption string
	Stage   string
	SHA     string
	Meta    map[string]any
	// AgentID and SessionID name the agent and session registering it.
	AgentID   string
	SessionID string
	// Now stamps CreatedAt; zero means time.Now.
	Now time.Time
}

// Add copies req.Source into req.Dir as <id><ext> and appends the item to
// the manifest, holding the manifest lock throughout. It returns the stored
// item.
func Add(req AddRequest) (ProofItem, error) {
	if _, err := ParseKind(string(req.Kind)); err != nil {
		return ProofItem{}, err
	}
	if strings.TrimSpace(req.Title) == "" {
		return ProofItem{}, errors.New("proof title is required")
	}
	if req.Dir == "" {
		return ProofItem{}, errors.New("proof directory is required")
	}
	meta, err := normalizeMeta(req.Meta)
	if err != nil {
		return ProofItem{}, fmt.Errorf("proof meta: %w", err)
	}
	req.Meta = meta
	switch req.Kind {
	case KindPerf:
		meta, err := NormalizePerfMeta(req.Meta)
		if err != nil {
			return ProofItem{}, err
		}
		req.Meta = meta
	case KindScreenshot:
		if err := CheckShotMeta(req.Meta); err != nil {
			return ProofItem{}, err
		}
	case KindTests:
		if err := CheckTestsMeta(req.Meta); err != nil {
			return ProofItem{}, err
		}
	case KindQuality:
		if err := checkQualityMeta(req.Meta); err != nil {
			return ProofItem{}, err
		}
	}
	if err := os.MkdirAll(req.Dir, 0o755); err != nil {
		return ProofItem{}, fmt.Errorf("create proof directory: %w", err)
	}

	lock, err := acquireLock(filepath.Join(req.Dir, lockFile))
	if err != nil {
		return ProofItem{}, err
	}
	defer lock.Close()

	m, err := Read(req.Dir)
	if err != nil {
		return ProofItem{}, err
	}
	if m.OrderID == "" {
		m.OrderID = req.OrderID
	}
	if err := checkReplaces(req.Meta, m.Items); err != nil {
		return ProofItem{}, err
	}

	id, err := newItemID(m.Items)
	if err != nil {
		return ProofItem{}, err
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	item := ProofItem{
		ID:        id,
		Kind:      req.Kind,
		Title:     req.Title,
		Caption:   req.Caption,
		File:      id + strings.ToLower(filepath.Ext(req.Source)),
		SHA:       req.SHA,
		Stage:     req.Stage,
		CreatedAt: now.UTC(),
		Meta:      req.Meta,
		AgentID:   strings.TrimSpace(req.AgentID),
		SessionID: strings.TrimSpace(req.SessionID),
	}
	if err := copyFileAtomic(req.Source, filepath.Join(req.Dir, item.File)); err != nil {
		return ProofItem{}, err
	}

	m.Items = append(m.Items, item)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return ProofItem{}, fmt.Errorf("encode proof manifest: %w", err)
	}
	if err := filex.WriteFileAtomic(filepath.Join(req.Dir, ManifestFile), append(data, '\n')); err != nil {
		return ProofItem{}, fmt.Errorf("write proof manifest: %w", err)
	}
	return item, nil
}

// Read returns the manifest in dir. A missing manifest is an empty one.
// Items is never nil, so it encodes as [].
func Read(dir string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{Items: []ProofItem{}}, nil
	}
	if err != nil {
		return Manifest{}, fmt.Errorf("read proof manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse proof manifest %s: %w", filepath.Join(dir, ManifestFile), err)
	}
	if m.Items == nil {
		m.Items = []ProofItem{}
	}
	return m, nil
}

// acquireLock takes the advisory lock at path, retrying until lockTimeout.
func acquireLock(path string) (*lockfile.Lock, error) {
	deadline := time.Now().Add(lockTimeout)
	for {
		lock, err := lockfile.TryLock(path)
		if err == nil {
			return lock, nil
		}
		var held *lockfile.AlreadyLockedError
		if !errors.As(err, &held) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w after %s: %s", ErrLockTimeout, lockTimeout, path)
		}
		time.Sleep(lockRetryInterval)
	}
}

// newItemID returns a random ID not used by any existing item.
func newItemID(existing []ProofItem) (string, error) {
	used := make(map[string]bool, len(existing))
	for _, it := range existing {
		used[it.ID] = true
	}
	for {
		var b [6]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", fmt.Errorf("generate proof id: %w", err)
		}
		id := "p-" + hex.EncodeToString(b[:])
		if !used[id] {
			return id, nil
		}
	}
}

// copyFileAtomic copies src to dst through a sibling temp file and rename,
// so a reader never sees a partial file.
func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open proof file: %w", err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".tmp.*")
	if err != nil {
		return fmt.Errorf("create proof media temp file: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("copy proof file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("close proof media temp file: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("chmod proof media: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("store proof media: %w", err)
	}
	return nil
}
