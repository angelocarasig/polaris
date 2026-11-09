package job

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// launchEnv makes the test binary start a job and exit at once, printing
// its Info: the job's caller is then gone, as a Bash call that ran
// `polaris job run` is.
const launchEnv = "POLARIS_TEST_LAUNCH_JOB"

// TestMain lets the test binary stand in for polaris: as a job runner, and
// as a caller that starts a job and exits.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == RunnerCommand {
		os.Exit(RunnerMain(os.Args[2:]))
	}
	if jobsDir := os.Getenv(launchEnv); jobsDir != "" {
		info, err := Start(jobsDir, Spec{Name: "survivor", Command: []string{"sh", "-c", "sleep 1; echo outlived >> marker; echo done"}, Dir: jobsDir}, os.Args[0], os.Environ())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(info)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("jobs run sh commands")
	}
}

func startJob(t *testing.T, jobsDir, name string, timeout time.Duration, script string) Info {
	t.Helper()
	info, err := Start(jobsDir, Spec{Name: name, Command: []string{"sh", "-c", script}, Dir: jobsDir, Timeout: timeout}, os.Args[0], os.Environ())
	if err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	t.Cleanup(func() { _, _ = Stop(context.Background(), jobsDir, name) })
	return info
}

// TestJobRunsAndWaitReportsItsEnd runs a job in its caller's directory,
// with its output in output.log, and waits for it: done with exit 0 and
// the output's tail, or failed with the command's own exit code.
func TestJobRunsAndWaitReportsItsEnd(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	info := startJob(t, dir, "build", 0, "pwd; for i in $(seq 1 50); do echo line-$i; done")
	if info.Status != StatusRunning && info.Status != StatusDone {
		t.Fatalf("started job = %+v, want it running (or already done)", info)
	}
	if info.Log != filepath.Join(dir, "build", "output.log") {
		t.Fatalf("log = %q, want the job's output.log", info.Log)
	}
	got, err := Wait(context.Background(), dir, "build", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusDone || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("waited job = %+v, want done with exit 0", got)
	}
	tail := WithTail(got).Tail
	lines := strings.Split(tail, "\n")
	if len(lines) != TailLines || lines[0] != "line-11" || lines[TailLines-1] != "line-50" {
		t.Fatalf("tail = %q, want the last %d lines", tail, TailLines)
	}
	output, _ := os.ReadFile(got.Log)
	if resolved, _ := filepath.EvalSymlinks(dir); !strings.Contains(string(output), resolved) && !strings.Contains(string(output), dir) {
		t.Fatalf("output = %q, want the job run in %s", output, dir)
	}
	var exit Exit
	if err := readJSON(filepath.Join(dir, "build", "exit.json"), &exit); err != nil || exit.ExitCode != 0 {
		t.Fatalf("exit.json = %+v, %v; want exit_code 0", exit, err)
	}

	startJob(t, dir, "test", 0, "echo failing; exit 7")
	got, err = Wait(context.Background(), dir, "test", 10*time.Second)
	if err != nil || got.Status != StatusFailed || got.ExitCode == nil || *got.ExitCode != 7 {
		t.Fatalf("failed job = %+v, %v; want failed with exit 7", got, err)
	}
}

// TestWaitTimesOutWithoutKilling returns a job still running when the
// wait's timeout passes, and leaves it running; a name already running is
// refused, and a finished one can run again.
func TestWaitTimesOutWithoutKilling(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	startJob(t, dir, "slow", 0, "sleep 2; echo finished")
	start := time.Now()
	got, err := Wait(context.Background(), dir, "slow", 300*time.Millisecond)
	if err != nil || got.Status != StatusRunning || got.ExitCode != nil {
		t.Fatalf("wait past its timeout = %+v, %v; want running with no exit code", got, err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("wait took %v, want about its 300ms timeout", elapsed)
	}
	if _, err := Start(dir, Spec{Name: "slow", Command: []string{"true"}, Dir: dir}, os.Args[0], os.Environ()); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("second start of a running job: %v, want a refusal", err)
	}
	got, err = Wait(context.Background(), dir, "slow", 10*time.Second)
	if err != nil || got.Status != StatusDone || !strings.Contains(WithTail(got).Tail, "finished") {
		t.Fatalf("job after the timed-out wait = %+v, %v; want it to have run to the end", got, err)
	}
	startJob(t, dir, "slow", 0, "echo again")
	if got, err := Wait(context.Background(), dir, "slow", 10*time.Second); err != nil || got.Status != StatusDone || WithTail(got).Tail != "again" {
		t.Fatalf("rerun = %+v, %v; want a fresh run", got, err)
	}
}

// TestJobTimeoutKillsIt kills a job that runs past its own --timeout and
// records exit 124.
func TestJobTimeoutKillsIt(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	startJob(t, dir, "hang", 300*time.Millisecond, "echo started; sleep 30")
	got, err := Wait(context.Background(), dir, "hang", 15*time.Second)
	if err != nil || got.Status != StatusFailed || !got.TimedOut || got.ExitCode == nil || *got.ExitCode != timedOutExitCode {
		t.Fatalf("timed-out job = %+v, %v; want failed, timed out, exit %d", got, err, timedOutExitCode)
	}
}

// TestStopKillsTheJobsGroup stops a job and what it started, and records
// that it was stopped.
func TestStopKillsTheJobsGroup(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	// The child sleeps in the background, so only a group kill ends it.
	startJob(t, dir, "server", 0, "sleep 30 & echo $! > child.pid; wait")
	pidFile := filepath.Join(dir, "child.pid")
	deadline := time.Now().Add(5 * time.Second)
	for !exists(pidFile) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	got, err := Stop(context.Background(), dir, "server")
	if err != nil || got.Status != StatusFailed || !got.Stopped {
		t.Fatalf("stopped job = %+v, %v; want failed and stopped", got, err)
	}
	data, _ := os.ReadFile(pidFile)
	pid := strings.TrimSpace(string(data))
	if pid == "" {
		t.Fatal("child pid not recorded")
	}
	if err := exec.Command("kill", "-0", pid).Run(); err == nil {
		t.Fatalf("background child %s outlived the stop", pid)
	}
}

// TestJobOutlivesItsCaller starts a job from a process that exits at once,
// as a Bash call does: the job runs on and records its end.
func TestJobOutlivesItsCaller(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	launcher := exec.Command(os.Args[0])
	launcher.Env = append(os.Environ(), launchEnv+"="+dir)
	out, err := launcher.Output()
	if err != nil {
		t.Fatalf("launcher: %v", err)
	}
	var started Info
	if err := json.Unmarshal(out, &started); err != nil || started.Status != StatusRunning {
		t.Fatalf("launcher printed %q (%v), want a running job", out, err)
	}
	got, err := Wait(context.Background(), dir, "survivor", 10*time.Second)
	if err != nil || got.Status != StatusDone {
		t.Fatalf("job after its caller exited = %+v, %v; want done", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "marker")); err != nil || strings.TrimSpace(string(data)) != "outlived" {
		t.Fatalf("marker = %q, %v; want the job to have run to the end", data, err)
	}
	infos, err := List(dir)
	if err != nil || len(infos) != 1 || infos[0].Name != "survivor" {
		t.Fatalf("list = %+v, %v; want the one job", infos, err)
	}
}

// TestJobGetsTheCallersEnvironment passes the caller's whole environment
// to the job, so a verify.sh in a job leases simulators as the calling
// agent.
func TestJobGetsTheCallersEnvironment(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	env := append(os.Environ(), "POLARIS_AGENT_ID=tester-1", "POLARIS_ORDER_ID=ALE-1", "POLARIS_PROJECT_DIR=/p", "POLARIS_SCRATCH=/s")
	if _, err := Start(dir, Spec{Name: "env", Command: []string{"sh", "-c", `echo "$POLARIS_AGENT_ID $POLARIS_ORDER_ID $POLARIS_PROJECT_DIR $POLARIS_SCRATCH"`}, Dir: dir}, os.Args[0], env); err != nil {
		t.Fatal(err)
	}
	got, err := Wait(context.Background(), dir, "env", 10*time.Second)
	if err != nil || WithTail(got).Tail != "tester-1 ALE-1 /p /s" {
		t.Fatalf("job env = %q, %v; want the caller's POLARIS_* values", WithTail(got).Tail, err)
	}
}

// TestJobRefusals refuses a name that could leave the jobs directory, an
// empty command, and a job that does not exist.
func TestJobRefusals(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"", "../x", "a/b", ".hidden"} {
		if _, err := Start(dir, Spec{Name: name, Command: []string{"true"}}, os.Args[0], nil); err == nil {
			t.Errorf("start of job %q succeeded, want a refusal", name)
		}
	}
	if _, err := Start(dir, Spec{Name: "empty"}, os.Args[0], nil); err == nil {
		t.Error("start with no command succeeded")
	}
	if _, err := Read(dir, "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("read of a missing job: %v", err)
	}
}
