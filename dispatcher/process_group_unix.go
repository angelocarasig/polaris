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

// configureDetachedProcess starts a session host in a session of its own:
// it leads its process group, has no controlling terminal, and so outlives
// the Polaris that started it and the terminal Polaris ran in.
func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// hostSignals are the signals a session host catches, so it outlives its
// agent: the agent, in the host's process group, gets them too.
var hostSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
