package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/simulator"
)

// SimulatorDriver clones and deletes simulators: simulator.Simctl on macOS.
type SimulatorDriver interface {
	Clone(ctx context.Context, golden, name string) (string, error)
	Delete(ctx context.Context, udid string) error
	List(ctx context.Context) ([]simulator.Device, error)
}

// simRunner holds the clones the loop made, by lease ID, so it can delete
// each once its lease ends, and the clones whose delete failed, by UDID,
// to try again later.
type simRunner struct {
	clones         map[string]simulator.Device
	pendingDeletes map[string]pendingDelete
}

// pendingDelete is a clone whose delete failed: how many times, and when
// to try again.
type pendingDelete struct {
	clone    simulator.Device
	failures int
	retryAt  time.Time
}

// simDeleteRetry is the wait before retrying a failed clone delete. It
// doubles with each failure, up to simDeleteRetryMax.
const (
	simDeleteRetry    = 30 * time.Second
	simDeleteRetryMax = 30 * time.Minute
)

// runSimulators keeps the simulators in step with the leases in canonical
// state: it records the configured capacity, deletes the clones of leases
// that ended (released, or reclaimed with their holder), and clones a
// simulator for each lease given a slot. Leases are read from canonical
// state each cycle, so a slot granted just before a crash is cloned after
// the restart.
func (l *Loop) runSimulators(ctx context.Context) error {
	if l.deps.Simulators == nil {
		return nil
	}
	if err := l.syncSimCapacity(); err != nil {
		return err
	}
	now := l.deps.Now()
	for udid, pending := range l.sims.pendingDeletes {
		if now.Before(pending.retryAt) {
			continue
		}
		delete(l.sims.pendingDeletes, udid)
		l.deleteClone(ctx, pending.clone, pending.failures, "an earlier delete failed")
	}
	for leaseID, clone := range l.sims.clones {
		if lease, ok := l.simLease(leaseID); ok && lease.Status == state.SimHeld {
			continue
		}
		delete(l.sims.clones, leaseID)
		l.deleteClone(ctx, clone, 0, "its lease ended")
	}

	changed := false
	for _, lease := range append([]state.SimLease(nil), l.canonical.Simulators.Leases...) {
		if lease.Status != state.SimCloning {
			continue
		}
		changed = true
		ios := l.config.Proof.IOS
		if ios == nil {
			if err := l.emitOrderEvent(ingest.EventSimCloneFailed, reducer.SimLeasePayload{
				LeaseID: lease.LeaseID, Error: "[proof.ios] is not configured in .polaris/config.toml",
			}); err != nil {
				return err
			}
			continue
		}
		udid, err := l.deps.Simulators.Clone(ctx, ios.GoldenSimulator, lease.Name)
		if err != nil && ctx.Err() != nil {
			// The loop is shutting down: the clone was cut short, not
			// refused. The lease stays cloning for the next loop.
			return ctx.Err()
		}
		if err != nil {
			l.logger.Warn("clone simulator failed", "lease", lease.LeaseID, "name", lease.Name, "error", err)
			if err := l.emitOrderEvent(ingest.EventSimCloneFailed, reducer.SimLeasePayload{LeaseID: lease.LeaseID, Error: err.Error()}); err != nil {
				return err
			}
			continue
		}
		l.sims.clones[lease.LeaseID] = simulator.Device{Name: lease.Name, UDID: udid}
		l.logger.Info("simulator cloned", "lease", lease.LeaseID, "name", lease.Name, "udid", udid)
		l.recordSimCloned(lease.OrderID, lease.Holder(), lease.LeaseID, lease.Name, udid)
		if err := l.emitOrderEvent(ingest.EventSimCloned, reducer.SimLeasePayload{LeaseID: lease.LeaseID, UDID: udid}); err != nil {
			return err
		}
	}
	if changed {
		return l.writeProjectionState()
	}
	return nil
}

// syncSimCapacity records [proof.ios] simulators in canonical state, or 0
// without [proof.ios], with this project's tag.
func (l *Loop) syncSimCapacity() error {
	want := reducer.SimCapacityPayload{Project: l.simProject()}
	if ios := l.config.Proof.IOS; ios != nil {
		want.Capacity = ios.Simulators
	}
	if pool := l.canonical.Simulators; pool.Capacity == want.Capacity && pool.Project == want.Project {
		return nil
	}
	return l.emitOrderEvent(ingest.EventSimCapacitySet, want)
}

// simProject is this project's tag in its clones' names.
func (l *Loop) simProject() string {
	return state.SimProjectTag(l.projectDir)
}

// deleteClone deletes a clone whose delete has failed failures times
// before. A clone that no longer exists is as good as deleted. Any other
// failure is kept and tried again after simDeleteRetry, doubled for each
// earlier failure up to simDeleteRetryMax.
func (l *Loop) deleteClone(ctx context.Context, clone simulator.Device, failures int, why string) {
	err := l.deps.Simulators.Delete(ctx, clone.UDID)
	if errors.Is(err, simulator.ErrNoDevice) {
		l.logger.Info("simulator already gone", "name", clone.Name, "udid", clone.UDID, "reason", why)
		return
	}
	if err != nil {
		wait := simDeleteRetry << min(failures, 10)
		wait = min(wait, simDeleteRetryMax)
		l.logger.Warn("delete simulator failed; trying again later", "name", clone.Name, "udid", clone.UDID, "retry_in", wait, "error", err)
		l.sims.pendingDeletes[clone.UDID] = pendingDelete{clone: clone, failures: failures + 1, retryAt: l.deps.Now().Add(wait)}
		return
	}
	l.logger.Info("simulator deleted", "name", clone.Name, "udid", clone.UDID, "reason", why)
}

// sweepSimulators runs at startup. It adopts the clones of held leases,
// fails a held lease whose clone is gone, and deletes every other clone of
// this project: a simulator named with this project's tag that holds no
// lease, whatever its order. Simulators of other projects, the golden
// simulator and every simulator not so named are left alone.
func (l *Loop) sweepSimulators(ctx context.Context) {
	ios := l.config.Proof.IOS
	if l.deps.Simulators == nil || ios == nil {
		return
	}
	devices, err := l.deps.Simulators.List(ctx)
	if err != nil {
		l.logger.Warn("list simulators failed; orphan clones are kept", "error", err)
		return
	}
	held := map[simulator.Device]string{}
	for _, lease := range l.canonical.Simulators.Leases {
		if lease.Status == state.SimHeld {
			held[simulator.Device{Name: lease.Name, UDID: lease.UDID}] = lease.LeaseID
		}
	}
	for _, device := range devices {
		if leaseID, ok := held[device]; ok {
			l.sims.clones[leaseID] = device
			delete(held, device)
			continue
		}
		if device.Name == ios.GoldenSimulator || !strings.HasPrefix(device.Name, state.SimProjectPrefix(l.simProject())) {
			continue
		}
		l.deleteClone(ctx, device, 0, "no lease holds it")
	}
	// A held lease left without its simulator was deleted by someone else;
	// its holder cannot use it, so it fails and frees its slot.
	for device, leaseID := range held {
		l.logger.Warn("simulator of a held lease is gone", "lease", leaseID, "name", device.Name, "udid", device.UDID)
		if err := l.emitOrderEvent(ingest.EventSimLost, reducer.SimLeasePayload{LeaseID: leaseID, Error: "clone deleted outside polaris"}); err != nil {
			l.logger.Warn("record lost simulator failed", "lease", leaseID, "error", err)
		}
	}
}

func (l *Loop) simLease(leaseID string) (state.SimLease, bool) {
	for _, lease := range l.canonical.Simulators.Leases {
		if lease.LeaseID == leaseID {
			return lease, true
		}
	}
	return state.SimLease{}, false
}

// simLeaseResult is a lease as sim-acquire answers it.
type simLeaseResult struct {
	LeaseID string `json:"lease_id"`
	Status  string `json:"status"`
	Name    string `json:"name"`
	UDID    string `json:"udid"`
	Error   string `json:"error"`
	// Behind is the holder ahead of a waiting lease, as order/holder.
	Behind string `json:"behind"`
}

// simExclusiveValue is the sim-acquire control's Value that asks for an
// exclusive lease.
const simExclusiveValue = "exclusive"

// controlSimAcquire requests a simulator for an agent, or for the order's
// running stage (TaskKey), and answers with the holder's lease.
func (l *Loop) controlSimAcquire(cmd ControlCommand) (any, error) {
	if l.config.Proof.IOS == nil {
		return nil, errors.New("[proof.ios] is not configured in .polaris/config.toml; simulators need it")
	}
	if l.deps.Simulators == nil {
		return nil, errors.New("this machine has no simulators (xcrun simctl is macOS only)")
	}
	if err := l.ensureCanonicalLoaded(); err != nil {
		return nil, err
	}
	if err := l.syncSimCapacity(); err != nil {
		return nil, err
	}
	p := reducer.SimRequestedPayload{
		OrderID: strings.TrimSpace(cmd.OrderID),
		AgentID: strings.TrimSpace(cmd.AgentID),
		TaskKey: strings.TrimSpace(cmd.TaskKey),
		// A measuring holder asks for the machine to itself.
		Exclusive: strings.TrimSpace(cmd.Value) == simExclusiveValue,
	}
	if err := l.emitOrderEvent(ingest.EventSimRequested, p); err != nil {
		return nil, err
	}
	if err := l.writeProjectionState(); err != nil {
		return nil, err
	}
	holder := p.AgentID
	if holder == "" {
		holder = p.TaskKey
	}
	for _, lease := range l.canonical.Simulators.Leases {
		if lease.OrderID == p.OrderID && lease.Holder() == holder {
			return simLeaseResult{
				LeaseID: lease.LeaseID, Status: string(lease.Status), Name: lease.Name, UDID: lease.UDID,
				Error: lease.Error, Behind: l.canonical.Simulators.Behind(lease.LeaseID),
			}, nil
		}
	}
	return nil, fmt.Errorf("simulator lease for %s/%s not found after the request", p.OrderID, holder)
}

// controlSimRelease ends a lease. The clone is deleted by the next
// runSimulators, in this cycle.
func (l *Loop) controlSimRelease(cmd ControlCommand) (any, error) {
	if err := l.ensureCanonicalLoaded(); err != nil {
		return nil, err
	}
	leaseID := strings.TrimSpace(cmd.LeaseID)
	if _, ok := l.simLease(leaseID); !ok {
		return nil, fmt.Errorf("simulator lease %q not found; it may have been reclaimed when its holder ended", leaseID)
	}
	if err := l.emitOrderEvent(ingest.EventSimReleased, reducer.SimLeasePayload{LeaseID: leaseID}); err != nil {
		return nil, err
	}
	if err := l.writeProjectionState(); err != nil {
		return nil, err
	}
	return map[string]string{"lease_id": leaseID}, nil
}
