//go:build !windows

package dispatcher

import (
	"os"
	"os/exec"
	"syscall"
)

// signalOwnChild sends SIGTERM, or SIGKILL when force is set, to the
// child alone.
func signalOwnChild(p *os.Process, force bool) error {
	if force {
		return p.Kill()
	}
	return p.Signal(syscall.SIGTERM)
}

// configureChildProcess starts the child as the leader of its own process
// group, so stopping a session stops everything it started.
func configureChildProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
