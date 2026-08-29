package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSendControlWaitsForTheLoopsAck appends a command where the loop reads
// commands, and returns the ack the loop writes for it.
func TestSendControlWaitsForTheLoopsAck(t *testing.T) {
	runtimeDir := t.TempDir()
	go func() {
		// A loop: wait for the command, then ack it among other acks.
		for {
			data, _ := os.ReadFile(filepath.Join(runtimeDir, "control.ndjson"))
			if len(data) > 0 {
				var cmd ControlCommand
				if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &cmd); err != nil {
					return
				}
				_ = appendAcks(filepath.Join(runtimeDir, "control-ack.ndjson"), []ControlAck{
					{ID: "someone-else", Status: "ok"},
					{ID: cmd.ID, Action: cmd.Action, Status: "ok", Result: json.RawMessage(`{"agent_id":"student-1"}`)},
				})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	ack, err := SendControl(context.Background(), runtimeDir, ControlCommand{Action: "agent-spawn", OrderID: "42"}, 5*time.Second)
	if err != nil {
		t.Fatalf("SendControl: %v", err)
	}
	if ack.Action != "agent-spawn" || string(ack.Result) != `{"agent_id":"student-1"}` {
		t.Fatalf("ack = %+v", ack)
	}
}

// TestSendControlTimesOutWhileTheLockIsHeld gives up within its timeout
// even when it cannot take the control lock.
func TestSendControlTimesOutWhileTheLockIsHeld(t *testing.T) {
	runtimeDir := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(runtimeDir, "control.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := acquireFileLock(lock.Fd()); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = releaseFileLock(lock.Fd())
		}
	}
	defer release()

	done := make(chan error, 1)
	go func() {
		_, err := SendControl(context.Background(), runtimeDir, ControlCommand{Action: "agent-stop"}, 200*time.Millisecond)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "control lock") {
			t.Fatalf("err = %v, want a timeout on the control lock", err)
		}
	case <-time.After(3 * time.Second):
		release()
		<-done
		t.Fatal("SendControl waited for the lock past its timeout")
	}
}

func TestSendControlWithoutALoopTimesOut(t *testing.T) {
	_, err := SendControl(context.Background(), t.TempDir(), ControlCommand{Action: "agent-stop"}, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "polaris start") {
		t.Fatalf("err = %v, want a timeout that asks whether the loop runs", err)
	}
}
