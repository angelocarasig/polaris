//go:build !windows

package metrics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
)

// TestCloseStopsTheCommentCheck stops the background worker on shutdown:
// Close cancels the comment check it is running, kills the processes the
// check started along with it, and returns once the worker has stopped.
// A report after Close starts nothing.
func TestCloseStopsTheCommentCheck(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit("2026-11-03T10:00:00Z", map[string]string{"main.go": "package main\n// one\n"}, "feat: a")
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	script := filepath.Join(dir, "comments.sh")
	body := "#!/bin/sh\nsleep 300 &\necho $! > '" + child + "'\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	src := &Source{RepoDir: r.dir, Ref: "main", RuntimeDir: t.TempDir(), CommentScript: script, Months: 1,
		Ratchet: config.DefaultRatchetPatterns(), Now: func() time.Time { return at("2026-11-30T12:00:00Z") }}
	if _, err := src.Report(context.Background()); err != nil {
		t.Fatal(err)
	}

	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for pid == 0 {
		if data, err := os.ReadFile(child); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		if time.Now().After(deadline) {
			t.Fatal("the comment check never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	closed := make(chan struct{})
	go func() { src.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return while the comment check ran")
	}
	deadline = time.Now().Add(5 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("the comment check's child %d outlived Close", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}

	report, err := src.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	running := src.running
	src.mu.Unlock()
	if running {
		t.Fatal("a report after Close started the worker again")
	}
	for _, w := range report.Warnings {
		if strings.HasPrefix(w, "comments at") {
			t.Fatalf("Close recorded the cancelled check as a failure: %q", w)
		}
	}
}
