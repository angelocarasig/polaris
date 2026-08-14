//go:build windows

package monitor

import "os/exec"

// ownGroup is a no-op: Windows has no process groups to signal.
func ownGroup(*exec.Cmd) {}
