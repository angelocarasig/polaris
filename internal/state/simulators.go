package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"time"
)

// SimLeaseStatus is where a simulator lease is: waiting for a slot, holding
// a slot while the loop clones its simulator, holding its simulator, or
// failed to get one.
type SimLeaseStatus string

const (
	SimWaiting SimLeaseStatus = "waiting"
	SimCloning SimLeaseStatus = "cloning"
	SimHeld    SimLeaseStatus = "held"
	// SimFailed holds no slot; Error says why the clone failed.
	SimFailed SimLeaseStatus = "failed"
)

// IsKnown reports whether s is one of the lease statuses.
func (s SimLeaseStatus) IsKnown() bool {
	switch s {
	case SimWaiting, SimCloning, SimHeld, SimFailed:
		return true
	}
	return false
}

// HasSlot reports whether a lease in status s counts toward the capacity.
func (s SimLeaseStatus) HasSlot() bool {
	return s == SimCloning || s == SimHeld
}

// SimClonePrefix starts every clone's name. The golden simulator must not
// use it.
const SimClonePrefix = "polaris-"

// SimProjectTag is a short stable tag for the project at root. Every
// project on a Mac shares the simulator namespace, so a clone's name
// carries its project's tag, and a project deletes only clones with its
// own.
func SimProjectTag(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:4])
}

// SimProjectPrefix starts the name of every clone of the project tagged
// project, and of no other project's.
func SimProjectPrefix(project string) string {
	return SimClonePrefix + project + "-"
}

// SimulatorPool is the leases on clones of the [proof.ios] golden
// simulator, shared by every order: at most Capacity hold a slot at once,
// and waiting leases get one in request order.
type SimulatorPool struct {
	Capacity int `json:"capacity"`
	// Project is the project's SimProjectTag, which new leases' clones are
	// named with.
	Project string `json:"project"`
	// Leases are in request order.
	Leases []SimLease `json:"leases"`
}

// SimLease is one holder's lease on a simulator. The holder is an agent of
// the order or, outside agents, the order's running stage: exactly one of
// AgentID and TaskKey is set.
type SimLease struct {
	LeaseID string `json:"lease_id"`
	OrderID string `json:"order_id"`
	AgentID string `json:"agent_id"`
	TaskKey string `json:"task_key"`
	// Project is the project tag the clone is named with, the pool's when
	// the lease was requested.
	Project string `json:"project"`
	// Name is the clone's simulator name, SimCloneName of the project and
	// holder.
	Name string `json:"name"`
	// Exclusive leases the machine for measuring: it is granted only when
	// no other lease holds a slot, and while it waits or holds, no other
	// lease is granted, so a profiler's timings see no other simulator
	// work, from any order.
	Exclusive bool           `json:"exclusive"`
	Status    SimLeaseStatus `json:"status"`
	// UDID is the clone's, once held.
	UDID string `json:"udid"`
	// Error is why the clone failed.
	Error       string    `json:"error"`
	RequestedAt time.Time `json:"requested_at"`
	// GrantedAt is when the lease got its slot.
	GrantedAt time.Time `json:"granted_at"`
}

// Holder is the lease's holder within its order: the agent ID or task key.
func (l SimLease) Holder() string {
	if l.AgentID != "" {
		return l.AgentID
	}
	return l.TaskKey
}

// SimCloneName is the clone's name for holder of order in the project
// tagged project.
func SimCloneName(project, orderID, holder string) string {
	return SimProjectPrefix(project) + orderID + "-" + holder
}

// Behind names the holder just ahead of a waiting lease in the queue, as
// order/holder: the lease it waits on. It is empty for any other lease.
func (p SimulatorPool) Behind(leaseID string) string {
	ahead := ""
	for _, lease := range p.Leases {
		if lease.LeaseID == leaseID {
			if lease.Status != SimWaiting {
				return ""
			}
			return ahead
		}
		if lease.Status != SimFailed {
			ahead = lease.OrderID + "/" + lease.Holder()
		}
	}
	return ""
}

// Clone returns a copy that shares nothing with p.
func (p SimulatorPool) Clone() SimulatorPool {
	if p.Leases != nil {
		p.Leases = append([]SimLease(nil), p.Leases...)
	}
	return p
}

// validateSimulators checks each lease and that its holder still holds it:
// leases are reclaimed when their agent, stage or order ends.
func (s *State) validateSimulators() error {
	seen := map[string]bool{}
	holders := map[string]string{}
	for _, lease := range s.Simulators.Leases {
		id := lease.LeaseID
		switch {
		case seen[id]:
			return fmt.Errorf("simulator lease %q appears twice", id)
		case !lease.Status.IsKnown():
			return fmt.Errorf("simulator lease %q has unknown status %q", id, lease.Status)
		case lease.AgentID == "" && lease.TaskKey == "":
			return fmt.Errorf("simulator lease %q names neither an agent nor a stage", id)
		case lease.AgentID != "" && lease.TaskKey != "":
			return fmt.Errorf("simulator lease %q names both an agent and a stage", id)
		case lease.Status == SimHeld && lease.UDID == "":
			return fmt.Errorf("simulator lease %q is held but has no udid", id)
		case lease.Project == "":
			return fmt.Errorf("simulator lease %q names no project", id)
		}
		order, ok := s.Orders[lease.OrderID]
		if !ok {
			return fmt.Errorf("simulator lease %q names order %q, which is not in the state", id, lease.OrderID)
		}
		if want := SimCloneName(lease.Project, lease.OrderID, lease.Holder()); lease.Name != want {
			return fmt.Errorf("simulator lease %q clone is named %q, not %q", id, lease.Name, want)
		}
		seen[id] = true
		key := lease.OrderID + "/" + lease.Holder()
		if other, ok := holders[key]; ok {
			return fmt.Errorf("simulator leases %q and %q are both held for %s", other, id, key)
		}
		holders[key] = id

		if order.Status.IsTerminal() {
			return fmt.Errorf("simulator lease %q is held for order %q, which is %s", id, lease.OrderID, order.Status)
		}
		if lease.AgentID != "" {
			agent, ok := order.agent(lease.AgentID)
			if !ok {
				return fmt.Errorf("simulator lease %q is held for agent %q, which order %q does not have", id, lease.AgentID, lease.OrderID)
			}
			if !agent.Status.IsLive() {
				return fmt.Errorf("simulator lease %q is held for agent %q, which is %s", id, lease.AgentID, agent.Status)
			}
		} else if !order.HasRunningStage(lease.TaskKey) {
			return fmt.Errorf("simulator lease %q is held for stage %q, which is not running", id, lease.TaskKey)
		}
	}
	return nil
}

// HasRunningStage reports whether the order has a stage with taskKey that
// is dispatching or running.
func (o OrderNode) HasRunningStage(taskKey string) bool {
	for _, stage := range o.Stages {
		if stage.TaskKey == taskKey && (stage.Status == StageDispatching || stage.Status == StageRunning) {
			return true
		}
	}
	return false
}
