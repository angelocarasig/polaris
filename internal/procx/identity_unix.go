//go:build !windows

package procx

import "syscall"

func processGroup(pid int) (int, error) {
	return syscall.Getpgid(pid)
}

// Terminate asks the process id names to stop, with its process group when
// it still leads the group it led at spawn. It does nothing unless the
// process is live, so a PID another process reused is never signalled.
func (id Identity) Terminate() { id.signal(syscall.SIGTERM) }

// ForceKill kills the process id names, as Terminate does.
func (id Identity) ForceKill() { id.signal(syscall.SIGKILL) }

func (id Identity) signal(sig syscall.Signal) {
	if !id.Live() {
		return
	}
	// The group is ours only while our process still leads it: a session
	// is started in a group of its own, with PGID equal to its PID.
	if id.PGID == id.PID {
		if pgid, err := syscall.Getpgid(id.PID); err == nil && pgid == id.PGID {
			_ = syscall.Kill(-id.PGID, sig)
			return
		}
	}
	_ = syscall.Kill(id.PID, sig)
}
