//go:build !windows

package monitor

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a process group of its own, as a session is.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
