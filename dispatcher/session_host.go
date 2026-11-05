package dispatcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/stamp"
)

// A session host is `polaris session-host`, a process of its own between
// Polaris and an agent. It runs the agent, writes its output to the session
// directory and feeds it the input Polaris appends there, so the agent
// outlives a restart of Polaris, which then reattaches to the files.
const (
	// SessionHostCommand is the hidden subcommand that runs a session host.
	SessionHostCommand = "session-host"

	// hostStdinFile is the agent's input: Polaris appends whole lines, the
	// host forwards them to the agent's stdin.
	hostStdinFile = "stdin.ndjson"
	// hostStdinEOFFile marks the input finished: once everything before it
	// is forwarded, the host closes the agent's stdin.
	hostStdinEOFFile = "stdin.eof"
	// hostExitFile is written, atomically, when the agent has exited and
	// its output is all written.
	hostExitFile = "exit.json"
	// hostLogFile takes the host's own output.
	hostLogFile = "host.log"
)

// hostPollInterval is how often the host looks for new input.
const hostPollInterval = 50 * time.Millisecond

// hostExit is the contents of exit.json.
type hostExit struct {
	ExitCode int `json:"exit_code"`
}

// hostStartFailedExitCode is the exit code a host records when its agent
// could not be started.
const hostStartFailedExitCode = 127

// SessionHostMain runs a session host from its arguments,
// `--dir <session dir> -- <agent> <args...>`, and returns its exit status.
func SessionHostMain(args []string) int {
	dir, argv, err := parseSessionHostArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "session-host:", err)
		return 2
	}
	if err := RunSessionHost(dir, argv); err != nil {
		fmt.Fprintln(os.Stderr, "session-host:", err)
		return 1
	}
	return 0
}

func parseSessionHostArgs(args []string) (string, []string, error) {
	dir := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dir":
			if i+1 >= len(args) {
				return "", nil, errors.New("--dir has no value")
			}
			i++
			dir = args[i]
		case "--":
			if dir == "" {
				return "", nil, errors.New("session directory not set")
			}
			if i+1 >= len(args) {
				return "", nil, errors.New("agent command not set")
			}
			return dir, args[i+1:], nil
		default:
			return "", nil, fmt.Errorf("unknown argument %q", args[i])
		}
	}
	return "", nil, errors.New("agent command not set")
}

// RunSessionHost runs argv in the host's working directory and environment
// and returns once it has exited and exit.json is written. A signal to the
// host is left to the agent, which shares its process group: the host waits
// for the agent to exit either way.
func RunSessionHost(dir string, argv []string) error {
	signals := make(chan os.Signal, 4)
	// Caught, not ignored: an ignored signal stays ignored in the agent.
	signal.Notify(signals, hostSignals...)
	defer signal.Stop(signals)
	go func() {
		for range signals {
		}
	}()

	stampedPath := filepath.Join(dir, "raw.ndjson")
	canonicalPath := filepath.Join(dir, "canonical.ndjson")
	stderrPath := filepath.Join(dir, "stderr.log")

	child, err := startProcess(exec.Command(argv[0], argv[1:]...))
	if err != nil {
		_ = os.WriteFile(stderrPath, []byte("start agent: "+err.Error()+"\n"), 0o644)
		return writeHostExit(dir, hostStartFailedExitCode)
	}
	go drainToFile(child.Stderr(), stderrPath)
	go forwardHostStdin(dir, child.Stdin(), child.Done())

	if err := stampHostOutput(child.Stdout(), stampedPath, canonicalPath); err != nil {
		fmt.Fprintln(os.Stderr, "session-host: process output:", err)
		// The agent must not block on output nobody reads.
		go func() { _, _ = io.Copy(io.Discard, child.Stdout()) }()
	}
	<-child.Done()
	exitCode, _ := child.ExitCode()
	return writeHostExit(dir, exitCode)
}

// stampHostOutput runs the stamp processor on the agent's output, writing
// raw.ndjson and canonical.ndjson, until the output ends.
func stampHostOutput(stdout io.Reader, stampedPath, canonicalPath string) error {
	stampedFile, err := os.Create(stampedPath)
	if err != nil {
		return fmt.Errorf("create stamped file: %w", err)
	}
	defer stampedFile.Close()
	canonicalFile, err := os.Create(canonicalPath)
	if err != nil {
		return fmt.Errorf("create canonical file: %w", err)
	}
	defer canonicalFile.Close()
	return stamp.NewProcessor().Process(context.Background(), stdout, stampedFile, canonicalFile)
}

func writeHostExit(dir string, exitCode int) error {
	data, err := json.Marshal(hostExit{ExitCode: exitCode})
	if err != nil {
		return err
	}
	return filex.WriteFileAtomic(filepath.Join(dir, hostExitFile), data)
}

// forwardHostStdin copies the lines Polaris appends to stdin.ndjson to the
// agent's stdin, whole lines only, until the agent exits. Once stdin.eof
// exists and everything is forwarded, it closes the agent's stdin.
func forwardHostStdin(dir string, stdin io.WriteCloser, exited <-chan struct{}) {
	path := filepath.Join(dir, hostStdinFile)
	eofPath := filepath.Join(dir, hostStdinEOFFile)
	ticker := time.NewTicker(hostPollInterval)
	defer ticker.Stop()
	var offset int64
	for {
		// Look for the marker before reading: input appended before it
		// was made is then read too.
		_, statErr := os.Stat(eofPath)
		finished := statErr == nil
		data, err := readFrom(path, offset)
		if err == nil {
			if !finished {
				if end := bytes.LastIndexByte(data, '\n'); end >= 0 {
					data = data[:end+1]
				} else {
					data = nil
				}
			}
			if len(data) > 0 {
				if _, err := stdin.Write(data); err != nil {
					return
				}
				offset += int64(len(data))
			}
		}
		if finished {
			_ = stdin.Close()
			return
		}
		select {
		case <-exited:
			return
		case <-ticker.C:
		}
	}
}

// readFrom returns the contents of path from offset to its current end.
func readFrom(path string, offset int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

// readHostExit reads the agent's exit code from the session's exit.json.
// ok is false while the host has not written it.
func readHostExit(dir string) (exitCode int, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, hostExitFile))
	if err != nil {
		return 0, false
	}
	var exit hostExit
	if err := json.Unmarshal(data, &exit); err != nil {
		return 0, false
	}
	return exit.ExitCode, true
}

// hostStdinWriter appends what is written to a session's stdin.ndjson,
// for its host to forward. Each Write must be whole lines: the host
// forwards nothing past the last newline.
type hostStdinWriter struct {
	path string
}

func (w hostStdinWriter) Write(p []byte) (int, error) {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := f.Write(p)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return n, err
}
