//go:build !windows

package metrics

import (
	"os/exec"
	"syscall"
)

// killGroupOnCancel starts cmd in a process group of its own and kills the
// group when cmd's context ends, so the comment check's own children (git,
// grep) die with it. The group is cmd's until Wait reaps it, so its ID
// cannot belong to another process yet.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
