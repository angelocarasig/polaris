package monitor

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/internal/procx"
)

// PidObserver checks session liveness against the process identity recorded
// in process.json: the PID must be running and have started when the
// session's process did, so a PID the OS has since given to another process
// does not count.
type PidObserver struct {
	runtimeDir string
}

func NewPidObserver(runtimeDir string) *PidObserver {
	return &PidObserver{runtimeDir: strings.TrimSpace(runtimeDir)}
}

func (o *PidObserver) Observe(sessionID string) (Observation, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return Observation{}, fmt.Errorf("session ID is required")
	}
	if o.runtimeDir == "" {
		return Observation{}, fmt.Errorf("runtime directory is required")
	}

	obs, err := canonicalLogObservation(o.runtimeDir, sessionID)
	if err != nil {
		return Observation{}, err
	}
	obs.Alive = SessionAlive(o.runtimeDir, sessionID)
	return obs, nil
}

// sessionIdentity reads the process identity a session's process.json
// records.
func sessionIdentity(runtimeDir, sessionID string) (procx.Identity, error) {
	return procx.ReadIdentity(filepath.Join(runtimeDir, "sessions", sessionID, "process.json"))
}

// SessionAlive reports whether the session's process is still running.
// False when process.json is missing or names a process that has exited.
func SessionAlive(runtimeDir, sessionID string) bool {
	id, err := sessionIdentity(runtimeDir, sessionID)
	return err == nil && id.Live()
}

// TerminateSession asks the session's process to stop. It signals nothing
// unless the process is verifiably the session's.
func TerminateSession(runtimeDir, sessionID string) {
	if id, err := sessionIdentity(runtimeDir, sessionID); err == nil {
		id.Terminate()
	}
}

// ForceKillSession kills the session's process, as TerminateSession does.
func ForceKillSession(runtimeDir, sessionID string) {
	if id, err := sessionIdentity(runtimeDir, sessionID); err == nil {
		id.ForceKill()
	}
}
