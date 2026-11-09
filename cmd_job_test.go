package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/angelocarasig/polaris/job"
)

// TestJobWaitExitCodes maps a wait's outcome to its exit code: 0 done, 1
// failed, 3 still running, and polaris exits with it, printing nothing
// more for a bare code.
func TestJobWaitExitCodes(t *testing.T) {
	for status, want := range map[job.Status]int{job.StatusDone: 0, job.StatusFailed: 1, job.StatusRunning: 3} {
		if got := jobWaitExit(job.Info{Status: status}); got != want {
			t.Errorf("exit code for %s = %d, want %d", status, got, want)
		}
	}
	var stderr bytes.Buffer
	if code := reportExit(&stderr, exitCodeError{code: 3}); code != 3 || stderr.Len() != 0 {
		t.Fatalf("bare exit code: %d, stderr %q; want 3 and nothing printed", code, stderr.String())
	}
	if code := reportExit(&stderr, fmt.Errorf("boom")); code != 1 || stderr.String() != "boom\n" {
		t.Fatalf("plain error: %d, stderr %q; want 1 and the message", code, stderr.String())
	}
}

// TestJobsLiveInTheCallersScratch puts jobs in $POLARIS_SCRATCH/jobs, and
// an agent without one in its own scratch directory.
func TestJobsLiveInTheCallersScratch(t *testing.T) {
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "tester-1")
	app := &App{projectDir: s.project}

	t.Setenv("POLARIS_SCRATCH", "/scratch/tester-1")
	if got, _ := jobsDir(app); got != filepath.Join("/scratch/tester-1", "jobs") {
		t.Fatalf("jobs dir with POLARIS_SCRATCH = %q", got)
	}
	t.Setenv("POLARIS_SCRATCH", "")
	want := filepath.Join(s.runtimeDir, "orders", "42", "agents", "tester-1", "scratch", "jobs")
	if got, _ := jobsDir(app); got != want {
		t.Fatalf("agent's jobs dir = %q, want %q", got, want)
	}
	t.Setenv("POLARIS_AGENT_ID", "../escape")
	if got, _ := jobsDir(app); got == want || filepath.Dir(filepath.Dir(got)) == s.runtimeDir {
		t.Fatalf("jobs dir for an unsafe agent ID = %q, want the temp fallback", got)
	}
}

// TestJobStatusOfAMissingJob names the job it could not find.
func TestJobStatusOfAMissingJob(t *testing.T) {
	newAgentCLISession(t)
	t.Setenv("POLARIS_SCRATCH", t.TempDir())
	if _, err := runRootCmd(t, "job", "status", "ghost"); err == nil {
		t.Fatal("status of a missing job succeeded")
	}
	out, err := runRootCmd(t, "job", "list")
	if err != nil || out != "[]\n" {
		t.Fatalf("list with no jobs = %q, %v; want []", out, err)
	}
}
