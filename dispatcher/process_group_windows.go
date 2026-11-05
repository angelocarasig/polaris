//go:build windows

package dispatcher

import (
	"os"
	"os/exec"
	"syscall"
)

func configureChildProcess(cmd *exec.Cmd) {
	// No process-group configuration required for Windows builds.
}

// detachedProcess is DETACHED_PROCESS: the host gets no console of its own
// and none of Polaris's.
const detachedProcess = 0x00000008

// configureDetachedProcess starts a session host apart from Polaris's
// console, so Ctrl-C there does not reach it.
func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
}

// hostSignals are the signals a session host catches, so it outlives its
// agent.
var hostSignals = []os.Signal{os.Interrupt}

// signalOwnChild ends the child: Windows cannot send it an interrupt.
func signalOwnChild(p *os.Process, _ bool) error {
	return p.Kill()
}
