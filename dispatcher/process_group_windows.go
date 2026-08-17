//go:build windows

package dispatcher

import (
	"os"
	"os/exec"
)

func configureChildProcess(cmd *exec.Cmd) {
	// No process-group configuration required for Windows builds.
}

// signalOwnChild ends the child: Windows cannot send it an interrupt.
func signalOwnChild(p *os.Process, _ bool) error {
	return p.Kill()
}
