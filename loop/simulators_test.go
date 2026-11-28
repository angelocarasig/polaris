package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/simulator"
)

// fakeSims is a simulator driver over an in-memory device list.
type fakeSims struct {
	mu       sync.Mutex
	devices  []simulator.Device
	cloneErr error
	// deleteErr makes Delete fail, leaving the device.
	deleteErr error
	clones    int
	deletes   int
	// deleted records the UDID of every Delete call.
	deleted []string
}

func (f *fakeSims) Clone(_ context.Context, golden, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cloneErr != nil {
		return "", f.cloneErr
	}
	f.clones++
	udid := fmt.Sprintf("U%d", f.clones)
	f.devices = append(f.devices, simulator.Device{Name: name, UDID: udid})
	return udid, nil
}

func (f *fakeSims) Delete(_ context.Context, udid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes++
	f.deleted = append(f.deleted, udid)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	for i, d := range f.devices {
		if d.UDID == udid {
			f.devices = append(f.devices[:i], f.devices[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("simctl delete %s: %w", udid, simulator.ErrNoDevice)
}

func (f *fakeSims) deleteCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deletes
}

func (f *fakeSims) List(context.Context) ([]simulator.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]simulator.Device(nil), f.devices...), nil
}

func (f *fakeSims) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for _, d := range f.devices {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	return names
}

func iosConfig(simulators int) config.Config {
	cfg := config.DefaultConfig()
	cfg.Proof.IOS = &config.IOSProofConfig{Project: "App.xcodeproj", Scheme: "App", GoldenSimulator: "Golden", Signing: "adhoc", Simulators: simulators}
	return cfg
}

// newSimEnv is newAgentEnv on a project with [proof.ios] and the given
// number of simulators, whose golden simulator exists, with running
// agents a and b.
func newSimEnv(t *testing.T, simulators int) (orderWorktreeEnv, *fakeSims) {
	t.Helper()
	env := newOrderWorktreeEnv(t, iosConfig(simulators), testOrder("42", "drive", "execute", "claude", "claude-opus-5-5"))
	sims := &fakeSims{devices: []simulator.Device{{Name: "Golden", UDID: "GOLDEN"}}}
	env.loop.deps.Simulators = sims
	env.cycle(t)
	env.spawn(t, "a", "sub")
	env.spawn(t, "b", "sub")
	env.cycle(t)
	return env, sims
}

// cloneName is this project's clone name for holder of order 42.
func (e orderWorktreeEnv) cloneName(holder string) string {
	return state.SimCloneName(state.SimProjectTag(e.loop.projectDir), "42", holder)
}

func (e orderWorktreeEnv) lease(t *testing.T, holder string) (state.SimLease, bool) {
	t.Helper()
	for _, lease := range e.loop.canonical.Simulators.Leases {
		if lease.Holder() == holder {
			return lease, true
		}
	}
	return state.SimLease{}, false
}

func (e orderWorktreeEnv) acquire(t *testing.T, agentID string) map[string]any {
	t.Helper()
	ack := e.control(t, ControlCommand{Action: "sim-acquire", OrderID: "42", AgentID: agentID})
	if ack.Status != "ok" {
		t.Fatalf("acquire for %s: %s", agentID, ack.Message)
	}
	var result map[string]any
	if err := json.Unmarshal(ack.Result, &result); err != nil {
		t.Fatalf("acquire result %s: %v", ack.Result, err)
	}
	return result
}

func TestAcquireClonesASimulatorForTheAgent(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	if got := env.loop.canonical.Simulators.Capacity; got != 2 {
		t.Fatalf("capacity = %d, want the config's 2", got)
	}
	result := env.acquire(t, "a")
	if result["status"] != "cloning" || result["name"] != env.cloneName("a") || result["lease_id"] == "" {
		t.Fatalf("acquire result = %v", result)
	}
	env.cycle(t)
	lease, _ := env.lease(t, "a")
	if lease.Status != state.SimHeld || lease.UDID != "U1" {
		t.Fatalf("lease = %+v, want held on U1", lease)
	}
	if got := sims.names(); !reflect.DeepEqual(got, []string{"Golden", env.cloneName("a")}) {
		t.Fatalf("simulators = %v", got)
	}
	// Acquiring again answers with the same lease and clones nothing.
	if again := env.acquire(t, "a"); again["lease_id"] != result["lease_id"] || again["udid"] != "U1" || again["status"] != "held" {
		t.Fatalf("second acquire = %v, want the held lease", again)
	}
	env.cycle(t)
	if sims.clones != 1 {
		t.Fatalf("cloned %d times, want once", sims.clones)
	}
}

// TestAcquirePastTheCapWaits queues the second agent behind the first, and
// a release deletes the first clone and clones the second.
func TestAcquirePastTheCapWaits(t *testing.T) {
	env, sims := newSimEnv(t, 1)
	first := env.acquire(t, "a")
	second := env.acquire(t, "b")
	if second["status"] != "waiting" || second["behind"] != "42/a" {
		t.Fatalf("second acquire = %v, want waiting behind 42/a", second)
	}
	env.cycle(t)

	ack := env.control(t, ControlCommand{Action: "sim-release", LeaseID: first["lease_id"].(string)})
	if ack.Status != "ok" {
		t.Fatalf("release: %s", ack.Message)
	}
	env.cycle(t)
	if _, ok := env.lease(t, "a"); ok {
		t.Fatal("a's lease outlived its release")
	}
	if lease, _ := env.lease(t, "b"); lease.Status != state.SimHeld {
		t.Fatalf("b's lease = %+v, want held once a released", lease)
	}
	if got := sims.names(); !reflect.DeepEqual(got, []string{"Golden", env.cloneName("b")}) {
		t.Fatalf("simulators = %v, want a's clone deleted and b's made", got)
	}
}

func TestCloneFailureFailsTheLease(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	sims.cloneErr = errors.New("only 12.0 GB free on /; cloning a simulator needs 20 GB")
	env.acquire(t, "a")
	env.cycle(t)
	lease, _ := env.lease(t, "a")
	if lease.Status != state.SimFailed || !strings.Contains(lease.Error, "needs 20 GB") {
		t.Fatalf("lease = %+v, want failed with the disk message", lease)
	}
}

// TestAgentEndDeletesItsClone reclaims the lease of an agent that ends and
// deletes its clone.
func TestAgentEndDeletesItsClone(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	env.acquire(t, "a")
	env.cycle(t)
	if ack := env.control(t, ControlCommand{Action: "agent-stop", OrderID: "42", AgentID: "a"}); ack.Status != "ok" {
		t.Fatalf("stop: %s", ack.Message)
	}
	env.cycle(t)
	if _, ok := env.lease(t, "a"); ok {
		t.Fatal("a's lease outlived the agent")
	}
	if got := sims.names(); !reflect.DeepEqual(got, []string{"Golden"}) {
		t.Fatalf("simulators = %v, want a's clone deleted", got)
	}
}

// TestRestartReclaimsAndSweepsClones reclaims the lease of an agent the
// restart ended, and deletes every clone of this project, named with its
// tag, that holds no lease, whatever its order. Every other simulator is
// left alone: the golden one, others by hand, and other projects' clones,
// even those of an order with the same ID, or one whose ID this project's
// order ID is a dash-prefix of.
func TestRestartReclaimsAndSweepsClones(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	env.acquire(t, "a")
	env.cycle(t)
	ours := state.SimProjectTag(env.loop.projectDir)
	theirs := state.SimProjectTag("/elsewhere/other-project")
	kept := []string{
		"manual-mihon",
		state.SimCloneName(theirs, "42", "a"),   // same order and holder, other project
		state.SimCloneName(theirs, "42-1", "b"), // order 42 is a dash-prefix of 42-1
		"polaris-42-1-b",                        // unnamed project: never ours to judge
	}
	for i, name := range kept {
		sims.devices = append(sims.devices, simulator.Device{Name: name, UDID: fmt.Sprintf("KEEP-%d", i)})
	}
	sims.devices = append(sims.devices,
		simulator.Device{Name: state.SimCloneName(ours, "42", "old"), UDID: "OLD"},
		simulator.Device{Name: state.SimCloneName(ours, "gone", "x"), UDID: "GONE-ORDER"},
	)

	restarted := newOrderWorktreeEnvAt(t, env.loop.projectDir)
	restarted.loop.config = iosConfig(2)
	restarted.loop.deps.Simulators = sims
	if err := restarted.loop.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(restarted.loop.canonical.Simulators.Leases) != 0 {
		t.Fatalf("leases = %+v, want a's reclaimed with the agent", restarted.loop.canonical.Simulators.Leases)
	}
	want := append([]string{"Golden"}, kept...)
	sort.Strings(want)
	if got := sims.names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("simulators = %v, want %v", got, want)
	}
}

// TestStartupFailsALeaseWhoseCloneIsGone fails a held lease when the
// startup sweep finds no simulator for it: someone deleted the clone.
func TestStartupFailsALeaseWhoseCloneIsGone(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	env.acquire(t, "a")
	env.acquire(t, "b")
	env.cycle(t)
	if err := sims.Delete(context.Background(), "U1"); err != nil {
		t.Fatal(err)
	}

	env.loop.sweepSimulators(context.Background())
	a, _ := env.lease(t, "a")
	if a.Status != state.SimFailed || a.Error != "clone deleted outside polaris" {
		t.Fatalf("a's lease = %+v, want failed: clone deleted outside polaris", a)
	}
	if b, _ := env.lease(t, "b"); b.Status != state.SimHeld {
		t.Fatalf("b's lease = %+v, want still held", b)
	}
}

// TestShutdownMidCloneLeavesTheLeaseToClone does not fail a lease whose
// clone was cut short by the loop shutting down: it is still cloning, so
// the next loop clones it.
func TestShutdownMidCloneLeavesTheLeaseToClone(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	env.acquire(t, "a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sims.cloneErr = ctx.Err()
	_ = env.loop.runSimulators(ctx)
	if lease, _ := env.lease(t, "a"); lease.Status != state.SimCloning {
		t.Fatalf("lease = %+v, want still cloning", lease)
	}
}

// TestFailedCloneDeleteIsRetried keeps trying to delete a released lease's
// clone, and an orphan the startup sweep found, on later cycles.
func TestFailedCloneDeleteIsRetried(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	lease := env.acquire(t, "a")
	env.cycle(t)
	sims.deleteErr = errors.New("simctl delete: device busy")
	sims.devices = append(sims.devices, simulator.Device{Name: env.cloneName("orphan"), UDID: "ORPHAN"})
	env.loop.sweepSimulators(context.Background())
	if ack := env.control(t, ControlCommand{Action: "sim-release", LeaseID: lease["lease_id"].(string)}); ack.Status != "ok" {
		t.Fatalf("release: %s", ack.Message)
	}
	env.cycle(t)
	if got := sims.names(); len(got) != 3 {
		t.Fatalf("simulators = %v, want both clones still there while delete fails", got)
	}

	sims.mu.Lock()
	sims.deleteErr = nil
	sims.mu.Unlock()
	later := time.Now().Add(time.Hour)
	env.loop.deps.Now = func() time.Time { return later }
	env.cycle(t)
	if got := sims.names(); !reflect.DeepEqual(got, []string{"Golden"}) {
		t.Fatalf("simulators = %v, want both clones deleted once delete works", got)
	}
}

// TestFailedCloneDeleteBacksOff waits longer before each retry of a delete
// that keeps failing, rather than trying every cycle.
func TestFailedCloneDeleteBacksOff(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	lease := env.acquire(t, "a")
	env.cycle(t)
	start := time.Now()
	env.loop.deps.Now = func() time.Time { return start }
	sims.mu.Lock()
	sims.deleteErr = errors.New("simctl delete: device busy")
	sims.mu.Unlock()
	if ack := env.control(t, ControlCommand{Action: "sim-release", LeaseID: lease["lease_id"].(string)}); ack.Status != "ok" {
		t.Fatalf("release: %s", ack.Message)
	}
	at := func(after time.Duration, wantDeletes int) {
		t.Helper()
		env.loop.deps.Now = func() time.Time { return start.Add(after) }
		env.cycle(t)
		if got := sims.deleteCalls(); got != wantDeletes {
			t.Fatalf("after %s: %d deletes, want %d", after, got, wantDeletes)
		}
	}
	at(0, 1)
	at(0, 1)
	at(simDeleteRetry-time.Second, 1)
	at(simDeleteRetry, 2)
	at(2*simDeleteRetry, 2)
	at(3*simDeleteRetry, 3)
}

// TestCloneAlreadyGoneCountsAsDeleted treats a delete refused because the
// device no longer exists (deleted outside Polaris) as done: it is not
// tried again.
func TestCloneAlreadyGoneCountsAsDeleted(t *testing.T) {
	env, sims := newSimEnv(t, 2)
	lease := env.acquire(t, "a")
	env.cycle(t)
	sims.mu.Lock()
	sims.devices = sims.devices[:1]
	sims.mu.Unlock()
	if ack := env.control(t, ControlCommand{Action: "sim-release", LeaseID: lease["lease_id"].(string)}); ack.Status != "ok" {
		t.Fatalf("release: %s", ack.Message)
	}
	env.cycle(t)
	later := time.Now().Add(time.Hour)
	env.loop.deps.Now = func() time.Time { return later }
	env.cycle(t)
	if got := sims.deleteCalls(); got != 1 || len(env.loop.sims.pendingDeletes) != 0 {
		t.Fatalf("%d deletes, %d pending; want the gone clone deleted once and nothing left to retry", got, len(env.loop.sims.pendingDeletes))
	}
}

func TestSimControlRefusals(t *testing.T) {
	env, _ := newSimEnv(t, 2)
	tests := []struct {
		name string
		cmd  ControlCommand
		want string
	}{
		{"unknown agent", ControlCommand{Action: "sim-acquire", OrderID: "42", AgentID: "ghost"}, `agent "ghost" not found`},
		{"unknown lease", ControlCommand{Action: "sim-release", LeaseID: "sim-404"}, `simulator lease "sim-404" not found`},
	}
	for _, tt := range tests {
		if ack := env.control(t, tt.cmd); ack.Status != "error" || !strings.Contains(ack.Message, tt.want) {
			t.Errorf("%s: ack = %+v, want an error containing %q", tt.name, ack, tt.want)
		}
	}

	env.loop.config.Proof.IOS = nil
	if ack := env.control(t, ControlCommand{Action: "sim-acquire", OrderID: "42", AgentID: "a"}); ack.Status != "error" || !strings.Contains(ack.Message, "[proof.ios]") {
		t.Fatalf("acquire without [proof.ios]: ack = %+v", ack)
	}
}
