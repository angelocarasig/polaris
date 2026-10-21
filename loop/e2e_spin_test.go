package loop

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// lockedBuffer is a log sink safe for the loop's goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) count(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), s)
}

// runAsRun cycles the loop for d the way Run wakes it: on each write to
// the runtime directory's orders.json, orders-next.json or control.ndjson,
// and on a 1-second tick. It returns how many cycles ran.
func (w *e2eWorld) runAsRun(d time.Duration) int {
	w.t.Helper()
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		w.t.Fatal(err)
	}
	defer watcher.Close()
	if err := watcher.Add(w.loop.runtimeDir); err != nil {
		w.t.Fatal(err)
	}
	trigger := make(chan struct{}, 1)
	go func() {
		for ev := range watcher.Events {
			if shouldTriggerRuntimeCycle(ev.Name) {
				enqueueRuntimeCycle(trigger)
			}
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	deadline := time.After(d)
	enqueueRuntimeCycle(trigger)
	cycles := 0
	for {
		select {
		case <-deadline:
			return cycles
		case <-ticker.C:
			enqueueRuntimeCycle(trigger)
		case <-trigger:
			w.cycle()
			cycles++
		}
	}
}

// TestDoneAgentWithDirtyWorktreeDoesNotSpin is the live gate's spin: a
// student reported done and ended, leaving an uncommitted change in its
// sub-branch worktree. Nothing changes after that, so the loop must go
// quiet, cycling on its tick alone, and while the order is active it must
// not warn about the kept worktree at all: the teacher may still reopen
// the student, who commits it.
func TestDoneAgentWithDirtyWorktreeDoesNotSpin(t *testing.T) {
	w := newE2EWorld(t)
	var logs lockedBuffer
	w.loop.logger = slog.New(slog.NewTextHandler(&logs, nil))
	w.cycle()
	w.scheduleThreeTickets()
	driver := w.driver("1")
	// Three live drivers, nothing changing: the loop is quiet already.
	if cycles := w.runAsRun(3 * time.Second); cycles > 8 {
		t.Errorf("with three drivers running and nothing changing, the loop cycled %d times in 3 s; want it quiet, about once a second", cycles)
	}
	tutor := w.spawn(driver, "--role", "teacher", "--skill", "tutor", "--model", "claude-opus-5-5", "--effort", "medium", "--goal", "Teach the zoom")
	teacher := w.agentSession("1", tutor)
	student := w.spawn(teacher, "--role", "student", "--skill", "learn", "--model", "claude-haiku-5-5", "--effort", "low",
		"--branch", "sub", "--goal", "Zoom")
	s := w.agentSession("1", student)
	writeIn(t, s.req.WorktreePath, "app/reader.go", "package app\n\nfunc ZoomLevel() int { return 2 }\n")
	// The live gate's student reported like this; its report is now
	// refused, naming the file.
	report := w.scratchFile("student.md", "# Done\n\nChanged reader.go.\n")
	if out, err := w.wait(w.start(s, "agent", "report", "--summary", report)); err == nil || !strings.Contains(out, "app/reader.go") {
		t.Fatalf("report with an uncommitted change = %q, %v; want it refused, naming the file", out, err)
	}
	// A worktree can still be left dirty, by a change after the report.
	e2eGit(t, s.req.WorktreePath, "checkout", "--", "app/reader.go")
	w.report(s, "# Done\n\nNothing to change.\n")
	writeIn(t, s.req.WorktreePath, "app/reader.go", "package app\n\nfunc ZoomLevel() int { return 2 }\n")
	w.finish(s)
	if status := e2eGitStatus(t, s.req.WorktreePath); status == "" {
		t.Fatal("the student's worktree is clean; the test needs it dirty")
	}

	if cycles := w.runAsRun(3 * time.Second); cycles > 8 {
		t.Errorf("the loop cycled %d times in 3 s with nothing changing; want it quiet, about once a second", cycles)
	}
	if n := logs.count("agent worktree kept"); n != 0 {
		t.Errorf("warned %d times about a done agent's kept worktree in an active order; want none", n)
	}
}
