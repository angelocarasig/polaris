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
// under the lock the loop holds while it reads and truncates the file.
func AppendControlCommand(runtimeDir string, cmd ControlCommand) error {
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return fmt.Errorf("create control directory: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(runtimeDir, "control.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open control lock: %w", err)
	}
	defer lock.Close()
	if err := acquireFileLock(lock.Fd()); err != nil {
		return fmt.Errorf("lock control file: %w", err)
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

// SendControl appends cmd for the loop and waits up to timeout for its ack.
// A command with no ID gets a unique one.
func SendControl(ctx context.Context, runtimeDir string, cmd ControlCommand, timeout time.Duration) (ControlAck, error) {
	if cmd.ID == "" {
		suffix := make([]byte, 4)
		_, _ = rand.Read(suffix)
		cmd.ID = fmt.Sprintf("cli-%d-%s", time.Now().UnixNano(), hex.EncodeToString(suffix))
	}
	if cmd.At.IsZero() {
		cmd.At = time.Now().UTC()
	}
	if err := AppendControlCommand(runtimeDir, cmd); err != nil {
		return ControlAck{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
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
