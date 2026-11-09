package job

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/procx"
)

// RunnerCommand is the hidden subcommand that runs one job: `polaris
// job-runner --dir <job dir> [--timeout <d>] -- <cmd> [args...]`.
const RunnerCommand = "job-runner"

// startFailedExitCode is the exit code recorded when the command could
// not be started, as a shell records a command it cannot find.
const startFailedExitCode = 127

// timedOutExitCode is the exit code recorded when the job ran past its
// timeout and was killed, as timeout(1) records it.
const timedOutExitCode = 124

// stopGrace is how long a job asked to stop has before it is killed.
var stopGrace = 10 * time.Second

// RunnerMain runs a job runner from its arguments and returns its exit
// status: 0 once exit.json is written, whatever the command's own status.
func RunnerMain(args []string) int {
	dir, timeout, argv, err := parseRunnerArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "job-runner:", err)
		return 2
	}
	if err := run(dir, timeout, argv); err != nil {
		fmt.Fprintln(os.Stderr, "job-runner:", err)
		return 1
	}
	return 0
}

func parseRunnerArgs(args []string) (dir string, timeout time.Duration, argv []string, err error) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dir", "--timeout":
			if i+1 >= len(args) {
				return "", 0, nil, fmt.Errorf("%s has no value", args[i])
			}
			if args[i] == "--dir" {
				dir = args[i+1]
			} else if timeout, err = time.ParseDuration(args[i+1]); err != nil {
				return "", 0, nil, fmt.Errorf("parse --timeout: %w", err)
			}
			i++
		case "--":
			if dir == "" {
				return "", 0, nil, errors.New("job directory not set")
			}
			if i+1 >= len(args) {
				return "", 0, nil, errors.New("job command not set")
			}
			return dir, timeout, args[i+1:], nil
		default:
			return "", 0, nil, fmt.Errorf("unknown argument %q", args[i])
		}
	}
	return "", 0, nil, errors.New("job command not set")
}

// run starts argv in a process group of its own, with its output in
// output.log, records both processes in job.json, and writes exit.json once
// the command has exited. The runner catches the signals that would end it
// with its caller, and kills the command's group when it runs past
// timeout.
func run(dir string, timeout time.Duration, argv []string) error {
	signals := make(chan os.Signal, 4)
	// Caught, not ignored: an ignored signal stays ignored in the command.
	signal.Notify(signals, dispatcher.HostSignals()...)
	defer signal.Stop(signals)
	go func() {
		for range signals {
		}
	}()

	out, err := os.OpenFile(filepath.Join(dir, outputFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return writeExit(dir, Exit{ExitCode: startFailedExitCode, EndedAt: time.Now().UTC(), Error: "open output log: " + err.Error()})
	}
	defer out.Close()

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = out, out
	dispatcher.OwnProcessGroup(cmd)
	self, _ := procx.Identify(os.Getpid())
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(out, "job-runner: start %s: %v\n", argv[0], err)
		return writeExit(dir, Exit{ExitCode: startFailedExitCode, EndedAt: time.Now().UTC(), Error: "start: " + err.Error()})
	}
	child, _ := procx.Identify(cmd.Process.Pid)
	if err := writeJSON(filepath.Join(dir, processFile), Process{Runner: self, Command: child}); err != nil {
		fmt.Fprintf(out, "job-runner: record processes: %v\n", err)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var deadline <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	timedOut := false
	var waitErr error
	select {
	case waitErr = <-exited:
	case <-deadline:
		timedOut = true
		fmt.Fprintf(out, "job-runner: timed out after %v; stopping the job\n", timeout)
		waitErr = stopAndWait(child, cmd.Process, exited)
	}
	exit := Exit{ExitCode: exitCode(cmd, waitErr), EndedAt: time.Now().UTC(), TimedOut: timedOut}
	if timedOut {
		exit.ExitCode = timedOutExitCode
	}
	if _, err := os.Stat(filepath.Join(dir, stopFile)); err == nil {
		exit.Stopped = true
	}
	return writeExit(dir, exit)
}

// stopAndWait asks the command's group to stop, kills it after stopGrace,
// and returns how the command exited.
func stopAndWait(child procx.Identity, process *os.Process, exited <-chan error) error {
	terminate(child, process, false)
	select {
	case err := <-exited:
		return err
	case <-time.After(stopGrace):
	}
	terminate(child, process, true)
	return <-exited
}

// terminate signals the command's group through its identity, or the
// command alone through its handle when it could not be identified.
func terminate(child procx.Identity, process *os.Process, force bool) {
	if child.Start != "" {
		if force {
			child.ForceKill()
		} else {
			child.Terminate()
		}
		return
	}
	_ = process.Kill()
}

// exitCode is the command's exit status: its code, or 128 plus the signal
// that ended it, as a shell reports it.
func exitCode(cmd *exec.Cmd, waitErr error) int {
	if cmd.ProcessState == nil {
		if waitErr != nil {
			return 1
		}
		return 0
	}
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return code
	}
	if sig, ok := signalOf(cmd.ProcessState); ok {
		return 128 + sig
	}
	return 1
}

func writeExit(dir string, exit Exit) error {
	return writeJSON(filepath.Join(dir, exitFile), exit)
}
