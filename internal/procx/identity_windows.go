//go:build windows

package procx

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

const processQueryLimitedInformation = 0x1000

// processStart reads the process's creation time (GetProcessTimes), in
// 100-nanosecond intervals since 1601.
func processStart(pid int) (string, error) {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(handle)
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return "", err
	}
	if creation.HighDateTime == 0 && creation.LowDateTime == 0 {
		return "", fmt.Errorf("process %d has no creation time", pid)
	}
	return fmt.Sprintf("%d", uint64(creation.HighDateTime)<<32|uint64(creation.LowDateTime)), nil
}

// processGroup is 0: Windows has no process groups.
func processGroup(int) (int, error) { return 0, nil }

// Terminate asks the process id names to stop, falling back to killing it.
// It does nothing unless the process is live, so a PID another process
// reused is never signalled.
func (id Identity) Terminate() {
	if !id.Live() {
		return
	}
	process, err := os.FindProcess(id.PID)
	if err != nil {
		return
	}
	if err := process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
		_ = process.Kill()
	}
}

// ForceKill kills the process id names, as Terminate does.
func (id Identity) ForceKill() {
	if !id.Live() {
		return
	}
	process, err := os.FindProcess(id.PID)
	if err != nil {
		return
	}
	_ = process.Kill()
}
