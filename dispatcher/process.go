package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/angelocarasig/polaris/internal/procx"
)

// ProcessHandle wraps an os/exec.Cmd with lifecycle primitives for child
// process management. It replaces what the tmux dispatcher provided: process isolation,
// liveness checking, and graceful shutdown.
type ProcessHandle struct {
	cmd *exec.Cmd
	// identity is the child as identified at spawn; signals go through it,
	// so they never reach a later process that reused the PID.
	identity procx.Identity

	stdin  io.WriteCloser
	stdout *outputPipe
	stderr *outputPipe

	done     chan struct{}
	doneOnce sync.Once

	mu       sync.Mutex
	exitCode int
	exited   bool
}

// processMetadata is written to process.json for crash recovery: the
// identity of the session's host, so it can be verified before it is
// signalled. Host marks a session a later Polaris can reattach to.
type processMetadata struct {
	procx.Identity
	SessionID string    `json:"session_id"`
	StartedAt time.Time `json:"started_at"`
	Host      bool      `json:"host"`
}

// StartProcess spawns a child process with process group isolation and
// returns a handle for lifecycle management.
func StartProcess(cmd *exec.Cmd) (*ProcessHandle, error) {
	configureChildProcess(cmd)
	return startProcess(cmd)
}

// startProcess spawns cmd as it is configured: a session host starts its
// agent this way, in the host's own process group, so a signal to the
// group reaches both.
func startProcess(cmd *exec.Cmd) (*ProcessHandle, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("create stdin pipe: %w", err)
	}
	// Our own pipes, not cmd.StdoutPipe: Wait closes the pipes it creates
	// as soon as the child exits, throwing away output nobody has read yet.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	stderr, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdout, stdoutW)
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW

	startErr := cmd.Start()
	// The child has its own copies of the write ends now; ours must close,
	// or the readers would never see the end of the output.
	closeAll(stdoutW, stderrW)
	if startErr != nil {
		closeAll(stdout, stderr)
		return nil, ProcessStartError{Cause: startErr}
	}

	// Identify the child before Wait reaps it: until then its PID cannot be
	// reused. A child that cannot be identified is never signalled.
	identity, _ := procx.Identify(cmd.Process.Pid)
	h := &ProcessHandle{
		cmd:      cmd,
		identity: identity,
		stdin:    stdin,
		stdout:   &outputPipe{file: stdout},
		stderr:   &outputPipe{file: stderr},
		done:     make(chan struct{}),
	}

	go h.wait()
	return h, nil
}

// outputGrace is how long a pipe may go unread after the child exits before
// its read end closes. A background process the child started can hold the
// write end open forever, so a reader would never see the output end; one
// still taking output keeps the pipe open.
const outputGrace = 2 * time.Second

// outputPipe is the read end of a child's output pipe. It remembers when
// it was last read, so it can close once the output goes unread.
type outputPipe struct {
	file     *os.File
	lastRead atomic.Int64 // unix nanoseconds
}

func (p *outputPipe) Read(b []byte) (int, error) {
	n, err := p.file.Read(b)
	if n > 0 {
		p.lastRead.Store(time.Now().UnixNano())
	}
	return n, err
}

func (p *outputPipe) Close() error { return p.file.Close() }

// closeWhenIdle closes the pipe once it has gone outputGrace without a
// read since exited.
func (p *outputPipe) closeWhenIdle(exited time.Time) {
	if exited.UnixNano() > p.lastRead.Load() {
		p.lastRead.Store(exited.UnixNano())
	}
	var check func()
	check = func() {
		idle := time.Since(time.Unix(0, p.lastRead.Load()))
		if idle >= outputGrace {
			_ = p.Close()
			return
		}
		time.AfterFunc(outputGrace-idle, check)
	}
	time.AfterFunc(outputGrace, check)
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// Stdin returns the write end of the child's stdin pipe.
func (h *ProcessHandle) Stdin() io.WriteCloser { return h.stdin }

// Stdout returns the read end of the child's stdout pipe.
func (h *ProcessHandle) Stdout() io.ReadCloser { return h.stdout }

// Stderr returns the read end of the child's stderr pipe.
func (h *ProcessHandle) Stderr() io.ReadCloser { return h.stderr }

// Done returns a channel that is closed when the process exits.
func (h *ProcessHandle) Done() <-chan struct{} { return h.done }

// PID returns the process ID, or 0 if the process hasn't started.
func (h *ProcessHandle) PID() int {
	if h.cmd.Process == nil {
		return 0
	}
	return h.cmd.Process.Pid
}

// ExitCode returns the exit code and whether the process has exited.
func (h *ProcessHandle) ExitCode() (int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.exitCode, h.exited
}

// Identity is the child process as identified at spawn.
func (h *ProcessHandle) Identity() procx.Identity { return h.identity }

// Terminate asks the child and its process group to stop and returns
// immediately. A child that has exited is left alone.
func (h *ProcessHandle) Terminate() error {
	if h.identity.Start == "" {
		return h.stopUnidentifiedChild(false)
	}
	h.identity.Terminate()
	return nil
}

// ForceKill kills the child and its process group and returns immediately.
func (h *ProcessHandle) ForceKill() error {
	if h.identity.Start == "" {
		return h.stopUnidentifiedChild(true)
	}
	h.identity.ForceKill()
	return nil
}

// stopUnidentifiedChild stops a child that could not be identified at
// spawn through cmd.Process, which refuses once Wait has reaped the child,
// so the signal can only reach our own child. Its process group is left
// alone: only the identity proves the group is still ours.
func (h *ProcessHandle) stopUnidentifiedChild(force bool) error {
	if h.cmd.Process == nil {
		return nil
	}
	err := signalOwnChild(h.cmd.Process, force)
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

func (h *ProcessHandle) wait() {
	err := h.cmd.Wait()
	h.mu.Lock()
	h.exited = true
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			h.exitCode = exitErr.ExitCode()
		} else {
			h.exitCode = -1
		}
	}
	h.mu.Unlock()
	h.doneOnce.Do(func() { close(h.done) })
	exited := time.Now()
	h.stdout.closeWhenIdle(exited)
	h.stderr.closeWhenIdle(exited)
}

// WriteProcessMetadata writes process.json, naming the session's host, to
// the session directory.
func WriteProcessMetadata(sessionDir, sessionID string, id procx.Identity, startedAt time.Time) error {
	sessionDir = strings.TrimSpace(sessionDir)
	if sessionDir == "" {
		return fmt.Errorf("session directory not set")
	}
	payload, err := json.Marshal(processMetadata{
		Identity:  id,
		SessionID: sessionID,
		StartedAt: startedAt.UTC(),
		Host:      true,
	})
	if err != nil {
		return fmt.Errorf("encode process metadata: %w", err)
	}
	path := filepath.Join(sessionDir, "process.json")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		return fmt.Errorf("write process metadata: %w", err)
	}
	return nil
}
