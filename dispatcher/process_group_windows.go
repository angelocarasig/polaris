//go:build windows

package dispatcher

import "os/exec"

func configureChildProcess(cmd *exec.Cmd) {
	// No process-group configuration required for Windows builds.
}
