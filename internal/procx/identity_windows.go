//go:build windows

package procx

import (
	"fmt"
	"syscall"
)

const (
	processTerminate               = 0x0001
	processQueryLimitedInformation = 0x1000
)

// processStart reads the process's creation time (GetProcessTimes), in
// 100-nanosecond intervals since 1601.
func processStart(pid int) (string, error) {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(handle)
	return creationTime(handle, pid)
}

func creationTime(handle syscall.Handle, pid int) (string, error) {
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

// Terminate stops the process id names. Windows cannot send another
// process an interrupt, so it ends the process as ForceKill does.
func (id Identity) Terminate() { id.terminate() }

// ForceKill ends the process id names. It does nothing unless the process
// is live, so a PID another process reused is never signalled.
func (id Identity) ForceKill() { id.terminate() }

// terminate opens one handle, checks the process behind it started when id
// says, and ends that same process: while the handle is open its PID
// cannot go to another process.
func (id Identity) terminate() {
	if id.PID <= 0 || id.Start == "" {
		return
	}
	handle, err := syscall.OpenProcess(processTerminate|processQueryLimitedInformation, false, uint32(id.PID))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(handle)
	if start, err := creationTime(handle, id.PID); err != nil || start != id.Start {
		return
	}
	_ = syscall.TerminateProcess(handle, 1)
}
