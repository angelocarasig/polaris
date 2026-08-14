//go:build !windows

package procx

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in a process group of its own, as a session is, so
// a wrong group signal reaches only it and never the test.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
