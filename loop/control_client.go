package loop

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AppendControlCommand adds cmd to the runtime directory's control file,
// under the lock the loop holds while it reads and truncates the file. It
// waits for the lock until ctx ends.
func AppendControlCommand(ctx context.Context, runtimeDir string, cmd ControlCommand) error {
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return fmt.Errorf("create control directory: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(runtimeDir, "control.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open control lock: %w", err)
	}
	defer lock.Close()
	for {
		locked, err := tryAcquireFileLock(lock.Fd())
		if err != nil {
			return fmt.Errorf("lock control file: %w", err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("control lock still held when the wait ended (%w); is the loop stuck?", ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer func() { _ = releaseFileLock(lock.Fd()) }()

	file, err := os.OpenFile(filepath.Join(runtimeDir, "control.ndjson"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open control file: %w", err)
	}
	defer file.Close()
	line, err := json.Marshal(cmd)
	if err != nil {
		return fmt.Errorf("encode control command: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("append control command: %w", err)
	}
	return nil
}

// SendControl appends cmd for the loop and waits for its ack; timeout
// bounds the whole send, the wait for the control lock included. A command
// with no ID gets a unique one.
func SendControl(ctx context.Context, runtimeDir string, cmd ControlCommand, timeout time.Duration) (ControlAck, error) {
	if cmd.ID == "" {
		suffix := make([]byte, 4)
		_, _ = rand.Read(suffix)
		cmd.ID = fmt.Sprintf("cli-%d-%s", time.Now().UnixNano(), hex.EncodeToString(suffix))
	}
	if cmd.At.IsZero() {
		cmd.At = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := AppendControlCommand(ctx, runtimeDir, cmd); err != nil {
		return ControlAck{}, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		ack, found, err := findAck(filepath.Join(runtimeDir, "control-ack.ndjson"), cmd.ID)
		if err != nil {
			return ControlAck{}, err
		}
		if found {
			return ack, nil
		}
		select {
		case <-ctx.Done():
			return ControlAck{}, fmt.Errorf("no answer to %s from the loop within %s; is `polaris start` running for this project?", cmd.Action, timeout)
		case <-ticker.C:
		}
	}
}

// findAck returns the ack with id from the ack file, if the loop wrote one.
func findAck(path, id string) (ControlAck, bool, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return ControlAck{}, false, nil
	}
	if err != nil {
		return ControlAck{}, false, fmt.Errorf("open control ack file: %w", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.Contains(line, id) {
			continue
		}
		var ack ControlAck
		if json.Unmarshal([]byte(line), &ack) == nil && ack.ID == id {
			return ack, true, nil
		}
	}
	return ControlAck{}, false, scanner.Err()
}
