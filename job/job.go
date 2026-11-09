// Package job runs long commands detached from the shell that starts them,
// for agents whose every Bash call ends after ten minutes. A job runs under
// a runner, `polaris job-runner`, started in a session of its own: the
// runner starts the command in a process group of its own, sends its
// output to output.log and writes exit.json when it ends. Everything lives
// in the job's directory, <jobs dir>/<name>, so any later call can wait on
// it, read it or stop it.
package job

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/procx"
)

// Files in a job's directory.
const (
	// specFile is the job as it was asked for, written before it starts.
	specFile = "job.json"
	// processFile names the runner and the command, once both run.
	processFile = "process.json"
	// outputFile takes the command's stdout and stderr.
	outputFile = "output.log"
	// exitFile is written, atomically, once the command has exited.
	exitFile = "exit.json"
	// stopFile marks a job asked to stop, so its exit says so.
	stopFile = "stop.requested"
	// runnerLogFile takes the runner's own output.
	runnerLogFile = "runner.log"
)

// TailLines is how many lines of output a wait shows.
const TailLines = 40

// startWait is how long Start waits for the runner to record the command.
const startWait = 5 * time.Second

// pollInterval is how often Wait and Stop look for the job's end.
var pollInterval = 200 * time.Millisecond

// namePattern keeps job names to one plain path segment.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Status is where a job is.
type Status string

const (
	StatusRunning Status = "running"
	// StatusDone is a job whose command exited 0.
	StatusDone Status = "done"
	// StatusFailed is a job whose command exited otherwise, was stopped,
	// timed out, or whose runner ended without recording its exit.
	StatusFailed Status = "failed"
)

// Spec is a job as it was asked for: job.json.
type Spec struct {
	Name    string   `json:"name"`
	Command []string `json:"command"`
	// Dir is the working directory the command runs in.
	Dir       string        `json:"dir"`
	Timeout   time.Duration `json:"timeout"`
	StartedAt time.Time     `json:"started_at"`
}

// Process is process.json: the runner, which records the end, and the
// command, the leader of the process group a stop signals.
type Process struct {
	Runner  procx.Identity `json:"runner"`
	Command procx.Identity `json:"command"`
}

// Exit is exit.json.
type Exit struct {
	ExitCode int       `json:"exit_code"`
	EndedAt  time.Time `json:"ended_at"`
	TimedOut bool      `json:"timed_out"`
	Stopped  bool      `json:"stopped"`
	// Error says why the command did not run or its end was not seen.
	Error string `json:"error"`
}

// Info is a job's state, as the CLI prints it.
type Info struct {
	Name      string     `json:"name"`
	Status    Status     `json:"status"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	Command   []string   `json:"command"`
	Dir       string     `json:"dir"`
	Log       string     `json:"log"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	TimedOut  bool       `json:"timed_out,omitempty"`
	Stopped   bool       `json:"stopped,omitempty"`
	Error     string     `json:"error,omitempty"`
	// Tail is the last TailLines lines of output, filled in by WithTail.
	Tail string `json:"tail,omitempty"`
}

// CheckName refuses a job name that is not one plain path segment.
func CheckName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("job name %q is not valid: use letters, digits, '.', '_' and '-'", name)
	}
	return nil
}

// Start runs spec as a job in jobsDir/<spec.Name>, under exe's job runner,
// with env, and returns once the runner has started the command (or
// failed to). It refuses a name whose job is still running; a finished
// job of the same name is replaced.
func Start(jobsDir string, spec Spec, exe string, env []string) (Info, error) {
	if err := CheckName(spec.Name); err != nil {
		return Info{}, err
	}
	if len(spec.Command) == 0 {
		return Info{}, errors.New("job command is empty: give it after --")
	}
	dir := filepath.Join(jobsDir, spec.Name)
	if info, err := Read(jobsDir, spec.Name); err == nil && info.Status == StatusRunning {
		return info, fmt.Errorf("job %s is already running (started %s); wait on it, or stop it first", spec.Name, info.StartedAt.Format(time.RFC3339))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Info{}, fmt.Errorf("create job directory: %w", err)
	}
	for _, name := range []string{specFile, processFile, outputFile, exitFile, stopFile, runnerLogFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return Info{}, fmt.Errorf("clear the last run of job %s: %w", spec.Name, err)
		}
	}
	spec.StartedAt = time.Now().UTC()
	if err := writeJSON(filepath.Join(dir, specFile), spec); err != nil {
		return Info{}, err
	}

	args := []string{RunnerCommand, "--dir", dir}
	if spec.Timeout > 0 {
		args = append(args, "--timeout", spec.Timeout.String())
	}
	cmd := exec.Command(exe, append(append(args, "--"), spec.Command...)...)
	cmd.Dir = spec.Dir
	cmd.Env = env
	dispatcher.DetachProcess(cmd)
	log, err := os.OpenFile(filepath.Join(dir, runnerLogFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return Info{}, fmt.Errorf("open job runner log: %w", err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	startErr := cmd.Start()
	_ = log.Close()
	if startErr != nil {
		return Info{}, fmt.Errorf("start job runner: %w", startErr)
	}
	// Reaped here when this process lives on; when it exits first, the
	// runner, in a session of its own, carries on regardless.
	go func() { _ = cmd.Wait() }()

	deadline := time.Now().Add(startWait)
	for time.Now().Before(deadline) {
		if exists(filepath.Join(dir, processFile)) || exists(filepath.Join(dir, exitFile)) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return Read(jobsDir, spec.Name)
}

// Read returns a job's state.
func Read(jobsDir, name string) (Info, error) {
	if err := CheckName(name); err != nil {
		return Info{}, err
	}
	dir := filepath.Join(jobsDir, name)
	var spec Spec
	if err := readJSON(filepath.Join(dir, specFile), &spec); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Info{}, fmt.Errorf("job %s not found in %s", name, jobsDir)
		}
		return Info{}, err
	}
	info := Info{
		Name: spec.Name, Command: spec.Command, Dir: spec.Dir, Log: filepath.Join(dir, outputFile),
		StartedAt: spec.StartedAt, Status: StatusRunning,
	}
	var exit Exit
	if err := readJSON(filepath.Join(dir, exitFile), &exit); err == nil {
		return finished(info, exit), nil
	}
	var proc Process
	if err := readJSON(filepath.Join(dir, processFile), &proc); err != nil {
		// The runner records the command within moments of starting.
		if time.Since(spec.StartedAt) > startWait {
			info.Status = StatusFailed
			info.Error = "the job runner never recorded the command; see " + filepath.Join(dir, runnerLogFile)
		}
		return info, nil
	}
	if !proc.Runner.Live() {
		// The runner may have written exit.json since it was read.
		if err := readJSON(filepath.Join(dir, exitFile), &exit); err == nil {
			return finished(info, exit), nil
		}
		info.Status = StatusFailed
		info.Error = "the job runner ended without recording the command's exit"
	}
	return info, nil
}

func finished(info Info, exit Exit) Info {
	code, ended := exit.ExitCode, exit.EndedAt
	info.ExitCode, info.EndedAt = &code, &ended
	info.TimedOut, info.Stopped, info.Error = exit.TimedOut, exit.Stopped, exit.Error
	info.Status = StatusFailed
	if code == 0 && !exit.TimedOut && !exit.Stopped {
		info.Status = StatusDone
	}
	return info
}

// WithTail returns info with the last TailLines lines of its output.
func WithTail(info Info) Info {
	info.Tail = tail(info.Log, TailLines)
	return info
}

// Wait waits for a job to end, at most timeout, and returns its state: a
// job still running when timeout passes is left running.
func Wait(ctx context.Context, jobsDir, name string, timeout time.Duration) (Info, error) {
	deadline := time.Now().Add(timeout)
	for {
		info, err := Read(jobsDir, name)
		if err != nil || info.Status != StatusRunning {
			return info, err
		}
		if !time.Now().Before(deadline) {
			return info, nil
		}
		wait := min(pollInterval, time.Until(deadline))
		select {
		case <-ctx.Done():
			return info, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// Stop stops a running job: its command's process group is asked to stop,
// and killed if it is still running stopGrace later. It returns the job's
// state once it has ended; a job that is not running is left as it is.
func Stop(ctx context.Context, jobsDir, name string) (Info, error) {
	info, err := Read(jobsDir, name)
	if err != nil || info.Status != StatusRunning {
		return info, err
	}
	dir := filepath.Join(jobsDir, name)
	if err := os.WriteFile(filepath.Join(dir, stopFile), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return info, fmt.Errorf("mark job %s stopping: %w", name, err)
	}
	var proc Process
	if err := readJSON(filepath.Join(dir, processFile), &proc); err != nil {
		return info, fmt.Errorf("job %s has no recorded process to stop yet; try again in a moment: %w", name, err)
	}
	proc.Command.Terminate()
	if info, err = Wait(ctx, jobsDir, name, stopGrace); err != nil || info.Status != StatusRunning {
		return info, err
	}
	proc.Command.ForceKill()
	if info, err = Wait(ctx, jobsDir, name, startWait); err != nil || info.Status != StatusRunning {
		return info, err
	}
	if !proc.Runner.Live() {
		// Nobody is left to record the end.
		_ = writeExit(dir, Exit{ExitCode: 128 + 9, EndedAt: time.Now().UTC(), Stopped: true, Error: "killed by polaris job stop"})
		return Read(jobsDir, name)
	}
	return info, fmt.Errorf("job %s is still running after it was killed", name)
}

// List returns the state of every job in jobsDir, by name.
func List(jobsDir string) ([]Info, error) {
	entries, err := os.ReadDir(jobsDir)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	infos := []Info{}
	for _, entry := range entries {
		if !entry.IsDir() || CheckName(entry.Name()) != nil {
			continue
		}
		if info, err := Read(jobsDir, entry.Name()); err == nil {
			infos = append(infos, info)
		}
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}

// tail returns the last n lines of the file at path; "" when unreadable.
func tail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const window = 64 << 10
	if info, err := f.Stat(); err == nil && info.Size() > window {
		if _, err := f.Seek(info.Size()-window, io.SeekStart); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	data = bytes.TrimRight(data, "\n")
	lines := strings.Split(string(data), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return filex.WriteFileAtomic(path, append(data, '\n'))
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}
