package dispatcher

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/procx"
)

func TestProcessHandleSpawnAndDone(t *testing.T) {
	cmd := exec.Command("echo", "hello")
	h, err := StartProcess(cmd)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}

	buf := make([]byte, 64)
	n, _ := h.Stdout().Read(buf)
	got := string(buf[:n])
	if got != "hello\n" {
		t.Fatalf("stdout = %q, want %q", got, "hello\n")
	}

	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit")
	}

	code, exited := h.ExitCode()
	if !exited {
		t.Fatal("expected exited = true")
	}
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// TestProcessHandleKeepsOutputOfAFastExit reads a process's output after it
// has exited and been reaped: reaping must not throw away output nobody has
// read yet.
func TestProcessHandleKeepsOutputOfAFastExit(t *testing.T) {
	h, err := StartProcess(exec.Command("echo", "hello"))
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit")
	}
	out, err := io.ReadAll(h.Stdout())
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	if string(out) != "hello\n" {
		t.Fatalf("stdout = %q, want %q", out, "hello\n")
	}
}

// TestProcessHandleKeepsOutputWhileItIsRead keeps the output open past the
// grace period while a slow reader is still taking it: the read ends close
// after the output goes unread, not at a fixed time after exit.
func TestProcessHandleKeepsOutputWhileItIsRead(t *testing.T) {
	h, err := StartProcess(exec.Command("echo", "abcdefghij"))
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	<-h.Done()

	var got []byte
	buf := make([]byte, 1)
	for {
		n, err := h.Stdout().Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			break
		}
		time.Sleep(300 * time.Millisecond) // 11 bytes take 3.3 s, past the grace period.
	}
	if string(got) != "abcdefghij\n" {
		t.Fatalf("stdout = %q, want all of it", got)
	}
}

// TestProcessHandleOutputEndsWhenAChildHoldsThePipe ends the output soon
// after the process exits, even while a background child it started still
// holds the pipe open.
func TestProcessHandleOutputEndsWhenAChildHoldsThePipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test requires sh")
	}
	h, err := StartProcess(exec.Command("sh", "-c", "sleep 30 & echo hi"))
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", "^sleep 30$").Run() })

	read := make(chan string, 1)
	go func() {
		out, _ := io.ReadAll(h.Stdout())
		read <- string(out)
	}()
	select {
	case out := <-read:
		if out != "hi\n" {
			t.Fatalf("stdout = %q, want %q", out, "hi\n")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stdout still open long after the process exited")
	}
}

func TestProcessHandleForceKill(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	h, err := StartProcess(cmd)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}

	if err := h.ForceKill(); err != nil {
		t.Fatalf("ForceKill: %v", err)
	}

	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("process did not exit after kill")
	}

	_, exited := h.ExitCode()
	if !exited {
		t.Fatal("expected exited = true after kill")
	}
}

func TestProcessHandlePID(t *testing.T) {
	cmd := exec.Command("echo", "hello")
	h, err := StartProcess(cmd)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	pid := h.PID()
	if pid <= 0 {
		t.Fatalf("PID = %d, want > 0", pid)
	}
	<-h.Done()
}

func TestProcessHandleNonZeroExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test requires sh")
	}
	cmd := exec.Command("sh", "-c", "exit 42")
	h, err := StartProcess(cmd)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	<-h.Done()

	code, exited := h.ExitCode()
	if !exited {
		t.Fatal("expected exited = true")
	}
	if code != 42 {
		t.Fatalf("exit code = %d, want 42", code)
	}
}

func TestWriteProcessMetadata(t *testing.T) {
	dir := t.TempDir()
	ts := time.Date(2026, 2, 27, 12, 0, 0, 0, time.UTC)

	id := procx.Identity{PID: 12345, PGID: 12345, Start: "1772193600.000123"}
	if err := WriteProcessMetadata(dir, "session-1", id, ts); err != nil {
		t.Fatalf("WriteProcessMetadata: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "process.json"))
	if err != nil {
		t.Fatalf("read process.json: %v", err)
	}
	want := `{"pid":12345,"pgid":12345,"start":"1772193600.000123","session_id":"session-1","started_at":"2026-02-27T12:00:00Z","host":true}`
	if string(data) != want {
		t.Fatalf("process.json =\n  %s\nwant\n  %s", data, want)
	}
	read, err := procx.ReadIdentity(filepath.Join(dir, "process.json"))
	if err != nil || read != id {
		t.Fatalf("ReadIdentity = %+v, %v; want %+v", read, err, id)
	}
}

// TestProcessHandleStopsItsChildWithoutAnIdentity stops a child that could
// not be identified at spawn: the handle still owns it until Wait reaps it.
func TestProcessHandleStopsItsChildWithoutAnIdentity(t *testing.T) {
	for name, stop := range map[string]func(*ProcessHandle) error{
		"terminate":  (*ProcessHandle).Terminate,
		"force kill": (*ProcessHandle).ForceKill,
	} {
		t.Run(name, func(t *testing.T) {
			h, err := StartProcess(exec.Command("sleep", "60"))
			if err != nil {
				t.Fatalf("StartProcess: %v", err)
			}
			h.identity = procx.Identity{}
			if err := stop(h); err != nil {
				t.Fatalf("stop: %v", err)
			}
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				_ = h.cmd.Process.Kill()
				t.Fatal("child still running")
			}
			// Once reaped, stopping again is a no-op.
			if err := stop(h); err != nil {
				t.Fatalf("stop after exit: %v", err)
			}
		})
	}
}

// TestProcessHandleRecordsItsIdentity checks that a started session process
// is identified at spawn, leading its own process group.
func TestProcessHandleRecordsItsIdentity(t *testing.T) {
	h, err := StartProcess(exec.Command("sleep", "60"))
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	t.Cleanup(func() {
		_ = h.ForceKill()
		<-h.Done()
	})
	id := h.Identity()
	want, err := procx.Identify(h.PID())
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if id != want || !id.Live() {
		t.Fatalf("identity = %+v, want live %+v", id, want)
	}
	if runtime.GOOS != "windows" && id.PGID != id.PID {
		t.Fatalf("identity = %+v, want the process leading its own group", id)
	}
}
