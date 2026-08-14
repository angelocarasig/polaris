package procx

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestMain lets a test start this binary as a long-lived process that is
// not ours to signal: PROCX_TEST_SLEEP=1 makes it sleep instead of testing.
func TestMain(m *testing.M) {
	if os.Getenv("PROCX_TEST_SLEEP") == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// sleeper is a running process and a channel closed when it exits.
type sleeper struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

func startSleeper(t *testing.T) sleeper {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "PROCX_TEST_SLEEP=1")
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleeper: %v", err)
	}
	s := sleeper{cmd: cmd, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-s.exited
	})
	return s
}

func (s sleeper) requireRunning(t *testing.T) {
	t.Helper()
	select {
	case <-s.exited:
		t.Fatal("the process was signalled")
	case <-time.After(300 * time.Millisecond):
	}
}

func (s sleeper) requireExit(t *testing.T) {
	t.Helper()
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the process is still running")
	}
}

func TestIdentifyNamesTheLiveProcess(t *testing.T) {
	id, err := Identify(os.Getpid())
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if id.PID != os.Getpid() || id.Start == "" {
		t.Fatalf("identity = %+v, want this process with a start time", id)
	}
	if runtime.GOOS != "windows" && id.PGID <= 0 {
		t.Fatalf("identity = %+v, want its process group", id)
	}
	if !id.Live() {
		t.Fatal("identity of this process is not live")
	}
	again, err := Identify(os.Getpid())
	if err != nil || again != id {
		t.Fatalf("second Identify = %+v, %v; want the same %+v", again, err, id)
	}
}

func TestIdentityIsNotLiveWithAnotherStart(t *testing.T) {
	id, err := Identify(os.Getpid())
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	for _, other := range []Identity{
		{PID: id.PID, PGID: id.PGID, Start: id.Start + "0"},
		{PID: id.PID, PGID: id.PGID},
		{PID: 0, Start: id.Start},
	} {
		if other.Live() {
			t.Errorf("%+v is live, want not", other)
		}
	}
}

func TestIdentityIsNotLiveOnceTheProcessExits(t *testing.T) {
	s := startSleeper(t)
	id, err := Identify(s.cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if !id.Live() {
		t.Fatal("running sleeper is not live")
	}
	_ = s.cmd.Process.Kill()
	s.requireExit(t)
	if id.Live() {
		t.Fatal("exited sleeper is still live")
	}
}

// TestSignalLeavesAProcessThatReusedThePID reproduces PID reuse: a recorded
// identity whose PID now belongs to another process must not be signalled.
func TestSignalLeavesAProcessThatReusedThePID(t *testing.T) {
	s := startSleeper(t)
	id, err := Identify(s.cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	stale := Identity{PID: id.PID, PGID: id.PID, Start: "started-long-ago"}

	stale.Terminate()
	stale.ForceKill()
	s.requireRunning(t)

	id.ForceKill()
	s.requireExit(t)
}

func TestReadIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "process.json")
	if err := os.WriteFile(path, []byte(`{"pid":42,"pgid":42,"start":"1700000000.000001","session_id":"s"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := ReadIdentity(path)
	if err != nil {
		t.Fatalf("ReadIdentity: %v", err)
	}
	if want := (Identity{PID: 42, PGID: 42, Start: "1700000000.000001"}); id != want {
		t.Fatalf("identity = %+v, want %+v", id, want)
	}
	if err := os.WriteFile(path, []byte(`{"pid":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIdentity(path); err == nil {
		t.Fatal("ReadIdentity accepted PID 0")
	}
}
