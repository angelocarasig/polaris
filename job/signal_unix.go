//go:build !windows

package job

import (
	"os"
	"syscall"
)

// signalOf is the signal that ended a process, if one did.
func signalOf(state *os.ProcessState) (int, bool) {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return 0, false
	}
	return int(status.Signal()), true
}
