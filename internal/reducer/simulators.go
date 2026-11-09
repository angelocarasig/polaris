package reducer

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// SimCapacityPayload is the payload of sim_capacity_set: the configured
// number of simulators, and the project's tag, which new clones are named
// with.
type SimCapacityPayload struct {
	Capacity int    `json:"capacity"`
	Project  string `json:"project"`
}

// SimRequestedPayload is the payload of sim_requested: the holder, an agent
// of the order or its running stage.
type SimRequestedPayload struct {
	OrderID string `json:"order_id"`
	AgentID string `json:"agent_id"`
	TaskKey string `json:"task_key"`
	// Exclusive asks for the machine to itself, for measuring: see
	// state.SimLease.Exclusive.
	Exclusive bool `json:"exclusive"`
}

// SimLeasePayload is the payload of the other simulator events. sim_cloned
// reads UDID, sim_clone_failed and sim_lost Error.
type SimLeasePayload struct {
	LeaseID string `json:"lease_id"`
	UDID    string `json:"udid"`
	Error   string `json:"error"`
}

// simLeaseID names the lease a sim_requested event creates.
func simLeaseID(event ingest.StateEvent) string {
	return "sim-" + strconv.FormatUint(uint64(event.ID), 10)
}

func reduceSimCapacitySet(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var payload SimCapacityPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return current, nil, fmt.Errorf("reduce sim_capacity_set: %w", err)
	}
	if payload.Capacity < 0 {
		return current, nil, fmt.Errorf("simulator capacity %d is negative", payload.Capacity)
	}
	next := current.Clone()
	next.Simulators.Capacity = payload.Capacity
	next.Simulators.Project = strings.TrimSpace(payload.Project)
	grantSimSlots(&next, event)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// reduceSimRequested queues a lease for its holder, which gets a slot at
// once when one is free. A holder with a lease keeps it; one whose clone
// failed gets a new lease.
func reduceSimRequested(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var p SimRequestedPayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce sim_requested: %w", err)
	}
	lease := state.SimLease{
		LeaseID:     simLeaseID(event),
		OrderID:     strings.TrimSpace(p.OrderID),
		AgentID:     strings.TrimSpace(p.AgentID),
		TaskKey:     strings.TrimSpace(p.TaskKey),
		Exclusive:   p.Exclusive,
		Status:      state.SimWaiting,
		RequestedAt: event.Timestamp,
	}
	if err := checkSimHolder(current, lease); err != nil {
		return current, nil, err
	}
	if lease.Project = current.Simulators.Project; lease.Project == "" {
		return current, nil, errors.New("simulator request before the project's tag was recorded; its clone could not be told from other projects'")
	}
	lease.Name = state.SimCloneName(lease.Project, lease.OrderID, lease.Holder())

	next := current.Clone()
	leases := next.Simulators.Leases[:0]
	for _, existing := range next.Simulators.Leases {
		if existing.OrderID == lease.OrderID && existing.Holder() == lease.Holder() {
			if existing.Status != state.SimFailed {
				return current, nil, nil
			}
			continue
		}
		leases = append(leases, existing)
	}
	next.Simulators.Leases = append(leases, lease)
	grantSimSlots(&next, event)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

// checkSimHolder refuses a lease for a holder that cannot hold one: an
// order that is gone or ended, an agent that is not live, or a stage that
// is not running.
func checkSimHolder(current state.State, lease state.SimLease) error {
	switch {
	case lease.AgentID == "" && lease.TaskKey == "":
		return fmt.Errorf("simulator request for order %q names neither an agent nor a stage", lease.OrderID)
	case lease.AgentID != "" && lease.TaskKey != "":
		return fmt.Errorf("simulator request for order %q names both an agent and a stage", lease.OrderID)
	}
	order, err := openAgentOrder(current, lease.OrderID)
	if err != nil {
		return err
	}
	if lease.AgentID != "" {
		i, found := agentIndex(order, lease.AgentID)
		if !found {
			return fmt.Errorf("agent %q not found in order %q", lease.AgentID, order.OrderID)
		}
		if status := order.Agents[i].Status; !status.IsLive() {
			return fmt.Errorf("agent %q is %s; only a live agent holds a simulator", lease.AgentID, status)
		}
		return nil
	}
	if !order.HasRunningStage(lease.TaskKey) {
		return fmt.Errorf("order %q has no running stage %q to hold a simulator", order.OrderID, lease.TaskKey)
	}
	return nil
}

// simLeaseTransitions are the lease events after sim_requested: from the
// status each applies to, what it does. A lease in another status, or one
// that is gone, ignores the event, so a late clone result is harmless.
var simLeaseTransitions = map[ingest.EventType]struct {
	from  state.SimLeaseStatus
	apply func(l *state.SimLease, p SimLeasePayload) error
}{
	ingest.EventSimCloned: {state.SimCloning, func(l *state.SimLease, p SimLeasePayload) error {
		if strings.TrimSpace(p.UDID) == "" {
			return fmt.Errorf("sim_cloned for lease %q has no udid", l.LeaseID)
		}
		l.Status = state.SimHeld
		l.UDID = strings.TrimSpace(p.UDID)
		return nil
	}},
	ingest.EventSimCloneFailed: {state.SimCloning, func(l *state.SimLease, p SimLeasePayload) error {
		l.Status = state.SimFailed
		l.Error = strings.TrimSpace(p.Error)
		return nil
	}},
	ingest.EventSimLost: {state.SimHeld, func(l *state.SimLease, p SimLeasePayload) error {
		l.Status = state.SimFailed
		l.UDID = ""
		l.Error = strings.TrimSpace(p.Error)
		return nil
	}},
}

func reduceSimLeaseEvent(current state.State, event ingest.StateEvent) (state.State, []Effect, error) {
	var p SimLeasePayload
	if err := decodeEventPayload(event, &p); err != nil {
		return current, nil, fmt.Errorf("reduce %s: %w", event.Type, err)
	}
	i := simLeaseIndex(current, strings.TrimSpace(p.LeaseID))
	if i < 0 {
		return current, nil, nil
	}
	next := current.Clone()
	if ingest.EventType(event.Type) == ingest.EventSimReleased {
		next.Simulators.Leases = append(next.Simulators.Leases[:i:i], next.Simulators.Leases[i+1:]...)
	} else {
		transition := simLeaseTransitions[ingest.EventType(event.Type)]
		lease := &next.Simulators.Leases[i]
		if lease.Status != transition.from {
			return current, nil, nil
		}
		if err := transition.apply(lease, p); err != nil {
			return current, nil, err
		}
	}
	grantSimSlots(&next, event)
	next.LastEventID = strconv.FormatUint(uint64(event.ID), 10)
	return next, nil, nil
}

func simLeaseIndex(s state.State, leaseID string) int {
	for i, lease := range s.Simulators.Leases {
		if lease.LeaseID == leaseID {
			return i
		}
	}
	return -1
}

// grantSimSlots gives free slots to waiting leases. Each slot goes to the
// waiting lease whose order holds the fewest slots, oldest first among
// equals, so one order's long verification can't hold every simulator
// while another order's pipeline waits at its first step. An exclusive
// lease waits for every slot to free and holds the pool alone: while one
// waits or holds, nothing else is granted.
func grantSimSlots(s *state.State, event ingest.StateEvent) {
	used := 0
	held := map[string]int{}
	for _, lease := range s.Simulators.Leases {
		if lease.Status.HasSlot() {
			if lease.Exclusive {
				return
			}
			used++
			held[lease.OrderID]++
		}
	}
	for i := range s.Simulators.Leases {
		lease := &s.Simulators.Leases[i]
		if lease.Status != state.SimWaiting || !lease.Exclusive {
			continue
		}
		if used == 0 && s.Simulators.Capacity > 0 {
			lease.Status = state.SimCloning
			lease.GrantedAt = event.Timestamp
		}
		return
	}
	for used < s.Simulators.Capacity {
		next := -1
		for i, lease := range s.Simulators.Leases {
			if lease.Status != state.SimWaiting {
				continue
			}
			if next < 0 || held[lease.OrderID] < held[s.Simulators.Leases[next].OrderID] {
				next = i
			}
		}
		if next < 0 {
			return
		}
		lease := &s.Simulators.Leases[next]
		lease.Status = state.SimCloning
		lease.GrantedAt = event.Timestamp
		held[lease.OrderID]++
		used++
	}
}

// reclaimSimLeases drops every lease whose holder ended: its order ended or
// left the state, its agent is no longer live, or its stage is no longer
// running. It runs after every event, so no path that ends a holder, a
// restart included, can leave its lease taking a slot; the freed slots go
// to waiting leases. The loop deletes the clones of dropped leases.
func reclaimSimLeases(next state.State, event ingest.StateEvent) state.State {
	keep := func(lease state.SimLease) bool { return checkSimHolder(next, lease) == nil }
	ended := false
	for _, lease := range next.Simulators.Leases {
		if !keep(lease) {
			ended = true
			break
		}
	}
	if !ended {
		return next
	}
	// The handler may have returned its input unchanged: copy before
	// writing, so the caller's state is never touched.
	next = next.Clone()
	leases := next.Simulators.Leases[:0]
	for _, lease := range next.Simulators.Leases {
		if keep(lease) {
			leases = append(leases, lease)
		}
	}
	next.Simulators.Leases = leases
	grantSimSlots(&next, event)
	return next
}
