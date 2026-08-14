//go:build darwin

package procx

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// processStart reads the process's start time from the kernel's process
// table (sysctl kern.proc.pid), to the microsecond.
func processStart(pid int) (string, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return "", err
	}
	start := info.Proc.P_starttime
	if start.Sec == 0 && start.Usec == 0 {
		return "", fmt.Errorf("process %d has no start time", pid)
	}
	return fmt.Sprintf("%d.%06d", int64(start.Sec), int64(start.Usec)), nil
}
