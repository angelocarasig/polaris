// Package procx provides cross-platform process utilities.
package procx

import (
	"encoding/json"
	"fmt"
	"os"
)

// Identity names one process instance. The OS hands a PID to a new process
// once the old one exits, so a PID alone can point at a stranger; the start
// time tells the instances apart. Polaris records a session's Identity in
// its process.json at spawn and signals nothing it cannot verify.
type Identity struct {
	PID int `json:"pid"`
	// PGID is the process group the process led at spawn; 0 on Windows,
	// which has no process groups.
	PGID int `json:"pgid"`
	// Start is the platform's record of when the process started, compared
	// only for equality.
	Start string `json:"start"`
}

// Identify returns the identity of the live process pid.
func Identify(pid int) (Identity, error) {
	if pid <= 0 {
		return Identity{}, fmt.Errorf("invalid PID %d", pid)
	}
	start, err := processStart(pid)
	if err != nil {
		return Identity{}, fmt.Errorf("start time of process %d: %w", pid, err)
	}
	pgid, err := processGroup(pid)
	if err != nil {
		return Identity{}, fmt.Errorf("process group of process %d: %w", pid, err)
	}
	return Identity{PID: pid, PGID: pgid, Start: start}, nil
}

// Live reports whether the process id names is still running: its PID is
// alive and started when id says. An identity without a start time is
// never live, since nothing tells it apart from a later process.
func (id Identity) Live() bool {
	if id.PID <= 0 || id.Start == "" {
		return false
	}
	start, err := processStart(id.PID)
	return err == nil && start == id.Start
}

// ReadIdentity reads the identity a session's process.json records.
func ReadIdentity(path string) (Identity, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Identity{}, err
	}
	var id Identity
	if err := json.Unmarshal(data, &id); err != nil {
		return Identity{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if id.PID <= 0 {
		return Identity{}, fmt.Errorf("%s: invalid PID %d", path, id.PID)
	}
	return id, nil
}
