//go:build windows

package enforce

import "os/exec"

// killGroupOnCancel leaves cmd's default: Windows has no process groups to
// kill, so cancelling kills the shell alone.
func killGroupOnCancel(*exec.Cmd) {}
