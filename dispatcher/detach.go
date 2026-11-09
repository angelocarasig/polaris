package dispatcher

import (
	"os"
	"os/exec"
)

// DetachProcess makes cmd start detached from its caller, as a session host
// is: in a session of its own on Unix, with no console on Windows, so it
// outlives the shell and process that started it.
func DetachProcess(cmd *exec.Cmd) { configureDetachedProcess(cmd) }

// OwnProcessGroup makes cmd start as the leader of a process group of its
// own, so everything it starts can be signalled together. It does nothing
// on Windows.
func OwnProcessGroup(cmd *exec.Cmd) { configureChildProcess(cmd) }

// HostSignals are the signals a detached host catches, so that a signal
// meant for what it runs does not end the host before it records the end.
func HostSignals() []os.Signal { return hostSignals }
