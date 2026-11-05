package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/angelocarasig/polaris/internal/procx"
)

// hostProcess is a session's host, as Polaris sees it: started by this
// Polaris, which reaps it, or by an earlier one, known by its identity
// alone. Signals go to the host's process group, which holds the agent.
type hostProcess struct {
	identity procx.Identity
	// process and exited are set when this Polaris started the host:
	// exited closes once it has been reaped.
	process *os.Process
	exited  chan struct{}
}

// startHost starts a session host detached from Polaris, with its own
// output going to logPath, and reaps it in the background. Polaris holds
// none of its pipes, so it runs on when Polaris exits.
func startHost(cmd *exec.Cmd, logPath string) (*hostProcess, error) {
	configureDetachedProcess(cmd)
	log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open session host log: %w", err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	startErr := cmd.Start()
	_ = log.Close()
	if startErr != nil {
		return nil, ProcessStartError{Cause: startErr}
	}
	// Identify the host before it is reaped: until then its PID cannot be
	// reused. A host that cannot be identified is never signalled by
	// identity.
	identity, _ := procx.Identify(cmd.Process.Pid)
	h := &hostProcess{identity: identity, process: cmd.Process, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(h.exited)
	}()
	return h, nil
}

// alive reports whether the host still runs.
func (h *hostProcess) alive() bool {
	if h.exited != nil {
		select {
		case <-h.exited:
			return false
		default:
			return true
		}
	}
	return h.identity.Live()
}

// Terminate asks the host's process group, the agent with it, to stop.
func (h *hostProcess) Terminate() error { return h.stop(false) }

// ForceKill kills the host's process group, the agent with it.
func (h *hostProcess) ForceKill() error { return h.stop(true) }

func (h *hostProcess) stop(force bool) error {
	if h.identity.Start != "" {
		if force {
			h.identity.ForceKill()
		} else {
			h.identity.Terminate()
		}
		return nil
	}
	// A host this Polaris could not identify is signalled through its own
	// handle, which refuses once the host is reaped; its group is left
	// alone, as only the identity proves the group is still ours.
	if h.process == nil {
		return nil
	}
	err := signalOwnChild(h.process, force)
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// readProcessMetadata reads a session's process.json.
func readProcessMetadata(sessionDir string) (processMetadata, error) {
	path := filepath.Join(sessionDir, "process.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return processMetadata{}, fmt.Errorf("read process metadata: %w", err)
	}
	var meta processMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return processMetadata{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return meta, nil
}
