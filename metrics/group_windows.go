//go:build windows

package metrics

import (
	"os/exec"
	"time"
)

// cancelWaitDelay bounds how long a cancelled comment check waits for its
// output to close once the shell is killed.
const cancelWaitDelay = 5 * time.Second

// killGroupOnCancel keeps cmd's default cancel, which kills the shell
// alone: Windows has no process groups to kill. Children the shell
// started may still hold its output open, so WaitDelay stops Wait waiting
// on them.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.WaitDelay = cancelWaitDelay
}
