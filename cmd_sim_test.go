package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/loop"
)

func runSimCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return runRootCmd(t, append([]string{"sim"}, args...)...)
}

// writeLease writes canonical state holding leases for order 42.
func writeLease(t *testing.T, runtimeDir string, leases ...state.SimLease) {
	t.Helper()
	st := state.State{
		Orders:        map[string]state.OrderNode{"42": {OrderID: "42", Status: state.OrderActive}},
		Mode:          state.RunModeAuto,
		SchemaVersion: statever.Current,
		LastEventID:   "1",
		Simulators:    state.SimulatorPool{Capacity: 1, Leases: leases},
	}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
}

func fastSimPolls(t *testing.T) {
	t.Helper()
	old := simPollInterval
	simPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { simPollInterval = old })
}

func TestSimAcquireSendsTheHolder(t *testing.T) {
	tests := []struct {
		name, agent, taskKey string
		args                 []string
		want                 loop.ControlCommand
	}{
		{"agent from the environment", "pilot-1", "", nil, loop.ControlCommand{Action: "sim-acquire", OrderID: "42", AgentID: "pilot-1"}},
		{"agent flag", "", "", []string{"--agent", "pilot-2"}, loop.ControlCommand{Action: "sim-acquire", OrderID: "42", AgentID: "pilot-2"}},
		{"stage outside an agent", "", "verify-ios", nil, loop.ControlCommand{Action: "sim-acquire", OrderID: "42", TaskKey: "verify-ios"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newAgentCLISession(t)
			t.Setenv("POLARIS_AGENT_ID", tt.agent)
			t.Setenv("POLARIS_TASK_KEY", tt.taskKey)
			f := startFakeLoop(t, s.runtimeDir, okAck(`{"lease_id":"sim-5","status":"waiting","behind":"41/pilot-1"}`))
			out, err := runSimCmd(t, append([]string{"acquire"}, tt.args...)...)
			if err != nil {
				t.Fatalf("acquire: %v\n%s", err, out)
			}
			cmd := f.only(t)
			tt.want.ID, tt.want.At = cmd.ID, cmd.At
			if !reflectEqualJSON(cmd, tt.want) {
				t.Fatalf("command = %+v, want %+v", cmd, tt.want)
			}
			if !strings.Contains(out, `"behind":"41/pilot-1"`) {
				t.Fatalf("output = %q, want the loop's answer", out)
			}
		})
	}
}

// TestSimAcquireWaitsForTheClone polls canonical state until the lease is
// held, then prints the lease and the clone's UDID.
func TestSimAcquireWaitsForTheClone(t *testing.T) {
	fastSimPolls(t)
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "pilot-1")
	startFakeLoop(t, s.runtimeDir, func(loop.ControlCommand) loop.ControlAck {
		writeLease(t, s.runtimeDir, state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "pilot-1", Name: "polaris-42-pilot-1", Status: state.SimCloning})
		go func() {
			time.Sleep(50 * time.Millisecond)
			writeLease(t, s.runtimeDir, state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "pilot-1", Name: "polaris-42-pilot-1", Status: state.SimHeld, UDID: "U7"})
		}()
		return loop.ControlAck{Status: "ok", Result: json.RawMessage(`{"lease_id":"sim-5","status":"cloning","name":"polaris-42-pilot-1"}`)}
	})
	out, err := runSimCmd(t, "acquire", "--wait")
	if err != nil {
		t.Fatalf("acquire --wait: %v\n%s", err, out)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["lease_id"] != "sim-5" || got["udid"] != "U7" || got["name"] != "polaris-42-pilot-1" {
		t.Fatalf("output = %q, want the held lease and its udid", out)
	}
}

func TestSimAcquireWaitReportsAFailedClone(t *testing.T) {
	fastSimPolls(t)
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "pilot-1")
	writeLease(t, s.runtimeDir, state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "pilot-1", Name: "polaris-42-pilot-1",
		Status: state.SimFailed, Error: "only 12.0 GB free on /Users/me; cloning a simulator needs 20 GB"})
	startFakeLoop(t, s.runtimeDir, okAck(`{"lease_id":"sim-5","status":"cloning"}`))
	if _, err := runSimCmd(t, "acquire", "--wait"); err == nil || !strings.Contains(err.Error(), "needs 20 GB") {
		t.Fatalf("err = %v, want the clone's failure", err)
	}
}

// TestSimAcquireWaitKeepsItsPlaceOnTimeout keeps the queued lease when the
// wait runs out, exiting 3, and a second acquire --wait resumes the same
// lease instead of queueing again.
func TestSimAcquireWaitKeepsItsPlaceOnTimeout(t *testing.T) {
	fastSimPolls(t)
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "pilot-1")
	waiting := state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "pilot-1", Name: "polaris-42-pilot-1", Status: state.SimWaiting}
	// tester-1 holds the only slot; pilot-1 queues behind it.
	holder := state.SimLease{LeaseID: "sim-4", OrderID: "42", AgentID: "tester-1", Name: "polaris-42-tester-1", Status: state.SimHeld, UDID: "U4"}
	writeLease(t, s.runtimeDir, holder, waiting)
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"lease_id":"sim-5","status":"waiting","behind":"42/tester-1"}`))

	out, err := runSimCmd(t, "acquire", "--wait", "--timeout", "100ms")
	var coded exitCodeError
	if !errors.As(err, &coded) || coded.ExitCode() != simQueuedExit || !strings.Contains(err.Error(), "behind 42/tester-1") ||
		!strings.Contains(err.Error(), "keeps its place") {
		t.Fatalf("err = %v, want exit 3 naming the holder ahead", err)
	}
	var queued map[string]string
	if err := json.Unmarshal([]byte(out), &queued); err != nil || queued["status"] != "queued" || queued["lease_id"] != "sim-5" || queued["behind"] != "42/tester-1" {
		t.Fatalf("output = %q, want the queued lease", out)
	}

	// The second call gets the same lease from the loop and waits on it
	// until tester-1 releases and the slot passes to it.
	go func() {
		time.Sleep(50 * time.Millisecond)
		held := waiting
		held.Status, held.UDID = state.SimHeld, "U7"
		writeLease(t, s.runtimeDir, held)
	}()
	out, err = runSimCmd(t, "acquire", "--wait", "--timeout", "7m")
	if err != nil {
		t.Fatalf("second acquire --wait: %v\n%s", err, out)
	}
	var held map[string]string
	if err := json.Unmarshal([]byte(out), &held); err != nil || held["status"] != "held" || held["lease_id"] != "sim-5" || held["udid"] != "U7" {
		t.Fatalf("output = %q, want sim-5 held", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cmds) != 2 || f.cmds[0].Action != "sim-acquire" || f.cmds[1].Action != "sim-acquire" {
		t.Fatalf("commands = %+v, want two acquires and no release", f.cmds)
	}
}

// TestSimReleaseWithoutALeaseReleasesTheCallers releases every lease the
// calling agent holds and no one else's.
func TestSimReleaseWithoutALeaseReleasesTheCallers(t *testing.T) {
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "student-1")
	writeLease(t, s.runtimeDir,
		state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "teacher-1", Name: "polaris-42-teacher-1", Status: state.SimHeld, UDID: "U5"},
		// Still queued: releasing cancels the request.
		state.SimLease{LeaseID: "sim-6", OrderID: "42", AgentID: "student-1", Name: "polaris-42-student-1", Status: state.SimWaiting},
	)
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"lease_id":"sim-6"}`))
	out, err := runSimCmd(t, "release")
	if err != nil {
		t.Fatalf("release: %v\n%s", err, out)
	}
	if strings.TrimSpace(out) != `{"released":["sim-6"]}` {
		t.Fatalf("output = %q, want sim-6 released", out)
	}
	if cmd := f.only(t); cmd.Action != "sim-release" || cmd.LeaseID != "sim-6" {
		t.Fatalf("command = %+v, want sim-6 released", cmd)
	}

	// A caller holding nothing releases nothing.
	t.Setenv("POLARIS_AGENT_ID", "gatherer-1")
	if out, err := runSimCmd(t, "release"); err != nil || strings.TrimSpace(out) != `{"released":[]}` {
		t.Fatalf("release with nothing held = %q, %v", out, err)
	}
}

// TestSimMinePrintsTheHeldLease prints the caller's simulator, and fails
// when it holds none or is still queued.
func TestSimMinePrintsTheHeldLease(t *testing.T) {
	s := newAgentCLISession(t)
	writeLease(t, s.runtimeDir,
		state.SimLease{LeaseID: "sim-5", OrderID: "42", AgentID: "teacher-1", Name: "polaris-42-teacher-1", Status: state.SimHeld, UDID: "U5"},
		state.SimLease{LeaseID: "sim-6", OrderID: "42", AgentID: "student-1", Name: "polaris-42-student-1", Status: state.SimWaiting},
	)
	t.Setenv("POLARIS_AGENT_ID", "teacher-1")
	if out, err := runSimCmd(t, "mine"); err != nil || out != "U5 polaris-42-teacher-1\n" {
		t.Fatalf("mine = %q, %v", out, err)
	}
	out, err := runSimCmd(t, "mine", "--json")
	var got heldSim
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got != (heldSim{Status: "held", LeaseID: "sim-5", UDID: "U5", Name: "polaris-42-teacher-1"}) {
		t.Fatalf("mine --json = %q, %v", out, err)
	}
	t.Setenv("POLARIS_AGENT_ID", "student-1")
	if _, err := runSimCmd(t, "mine"); err == nil || !strings.Contains(err.Error(), "sim-6 is waiting behind 42/teacher-1") {
		t.Fatalf("mine while queued: err = %v", err)
	}
	t.Setenv("POLARIS_AGENT_ID", "gatherer-1")
	if _, err := runSimCmd(t, "mine"); err == nil || !strings.Contains(err.Error(), "polaris sim acquire --wait") {
		t.Fatalf("mine with none: err = %v", err)
	}
}

func TestSimReleaseSendsTheLease(t *testing.T) {
	s := newAgentCLISession(t)
	f := startFakeLoop(t, s.runtimeDir, okAck(`{"lease_id":"sim-5"}`))
	if out, err := runSimCmd(t, "release", "sim-5"); err != nil {
		t.Fatalf("release: %v\n%s", err, out)
	}
	if cmd := f.only(t); cmd.Action != "sim-release" || cmd.LeaseID != "sim-5" {
		t.Fatalf("command = %+v", cmd)
	}
}

// TestSimRefusesUnsafeIDs refuses IDs that are not plain names before it
// sends anything.
func TestSimRefusesUnsafeIDs(t *testing.T) {
	s := newAgentCLISession(t)
	f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
	for _, args := range [][]string{
		{"release", "../../x"},
		{"acquire", "--agent", "../../x"},
		{"acquire", "--agent", "pilot-1", "--order", "../../x"},
	} {
		if _, err := runSimCmd(t, args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cmds) != 0 {
		t.Fatalf("sent %+v, want nothing", f.cmds)
	}
}
