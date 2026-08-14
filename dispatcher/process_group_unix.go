//go:build !windows

package dispatcher

import (
	"os/exec"
	"syscall"
)

// configureChildProcess starts the child as the leader of its own process
// group, so stopping a session stops everything it started.
func configureChildProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
