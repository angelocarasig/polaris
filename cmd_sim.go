package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/spf13/cobra"
)

// simPollInterval is how often `sim acquire --wait` reads canonical state.
var simPollInterval = 2 * time.Second

// simWaitTimeout is how long `sim acquire --wait` waits by default: under
// the 10 minutes one Bash call of an agent may run, so the call returns
// while the agent can still act on its answer.
const simWaitTimeout = 9 * time.Minute

// simQueuedExit is the exit status of `sim acquire --wait` when the wait
// ran out with the lease still queued: the caller runs it again.
const simQueuedExit = 3

var (
	// plainIDPattern is an order ID or task key: one plain path segment.
	plainIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	agentIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	leaseIDPattern = regexp.MustCompile(`^sim-[0-9]+$`)
)

// checkID refuses an ID that does not match pattern, so no ID can reach a
// path or a simulator name it should not.
func checkID(kind, id string, pattern *regexp.Regexp) error {
	if !pattern.MatchString(id) {
		return fmt.Errorf("%s %q is not a valid ID", kind, id)
	}
	return nil
}

// newSimCmd builds `polaris sim`: leases on clones of the [proof.ios]
// golden simulator, shared by every order through the loop.
func newSimCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sim",
		Short: cmdmeta.Short("sim"),
	}
	cmd.AddCommand(newSimAcquireCmd(app), newSimReleaseCmd(app), newSimMineCmd(app))
	return cmd
}

// simHolder is who a lease is for: an agent of the order or, outside
// agents, the order's running stage.
type simHolder struct {
	orderID, agentID, taskKey string
}

func (h simHolder) name() string {
	if h.agentID != "" {
		return h.agentID
	}
	return h.taskKey
}

// holds reports whether lease is the holder's.
func (h simHolder) holds(lease state.SimLease) bool {
	return lease.OrderID == h.orderID && lease.Holder() == h.name()
}

// holderFlags adds --order, --agent and --stage, which name the holder.
func holderFlags(cmd *cobra.Command, order, agentID, stage *string) {
	orderFlag(cmd, order)
	cmd.Flags().StringVar(agentID, "agent", "", "Agent that holds the simulator (default: $POLARIS_AGENT_ID)")
	cmd.Flags().StringVar(stage, "stage", "", "Stage that holds the simulator, outside an agent (default: $POLARIS_TASK_KEY)")
}

// resolveSimHolder is the holder from the flags, else the session's
// environment: its agent, else its stage.
func resolveSimHolder(order, agentID, stage string) (simHolder, error) {
	orderID, err := resolveOrder(order)
	if err != nil {
		return simHolder{}, err
	}
	h := simHolder{orderID: orderID}
	if h.agentID = firstNonEmpty(agentID, os.Getenv("POLARIS_AGENT_ID")); h.agentID == "" {
		h.taskKey = firstNonEmpty(stage, os.Getenv("POLARIS_TASK_KEY"))
	}
	switch {
	case h.agentID != "":
		err = checkID("agent", h.agentID, agentIDPattern)
	case h.taskKey != "":
		err = checkID("stage", h.taskKey, plainIDPattern)
	default:
		err = errors.New("holder not set: run inside an agent or stage session, or pass --agent")
	}
	return h, err
}

// heldSim is a held lease as `sim acquire --wait` and `sim mine` print it.
type heldSim struct {
	Status  string `json:"status"`
	LeaseID string `json:"lease_id"`
	UDID    string `json:"udid"`
	Name    string `json:"name"`
}

func newSimAcquireCmd(app *App) *cobra.Command {
	var order, agentID, stage string
	var wait, exclusive bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "acquire",
		Short: cmdmeta.Short("sim", "acquire"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			holder, err := resolveSimHolder(order, agentID, stage)
			if err != nil {
				return err
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			// The loop answers with the holder's lease when it has one, so
			// acquiring again resumes the queued request instead of
			// queueing twice.
			control := loop.ControlCommand{Action: "sim-acquire", OrderID: holder.orderID, AgentID: holder.agentID, TaskKey: holder.taskKey}
			if exclusive {
				control.Value = "exclusive"
			}
			ack, err := loop.SendControl(cmd.Context(), runtimeDir, control, controlWait)
			if err != nil {
				return err
			}
			if !wait || ack.Status == "error" {
				if err := printJSON(cmd.OutOrStdout(), ack); err != nil {
					return err
				}
				if ack.Status == "error" {
					return errors.New(ack.Message)
				}
				return nil
			}
			var lease struct {
				LeaseID string `json:"lease_id"`
				Behind  string `json:"behind"`
			}
			if err := json.Unmarshal(ack.Result, &lease); err != nil || lease.LeaseID == "" {
				return fmt.Errorf("the loop answered sim-acquire without a lease: %s", ack.Result)
			}
			return waitForSim(cmd, runtimeDir, lease.LeaseID, lease.Behind, timeout)
		},
	}
	holderFlags(cmd, &order, &agentID, &stage)
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the simulator is cloned, then print its udid")
	cmd.Flags().DurationVar(&timeout, "timeout", simWaitTimeout, "How long --wait waits; the lease stays queued after it (exit 3)")
	cmd.Flags().BoolVar(&exclusive, "exclusive", false, "Take the machine alone for measuring: granted once no other simulator is leased, and none is granted while it is held. Release it as soon as measuring ends")
	return cmd
}

// waitForSim reads canonical state until the lease holds its clone, then
// prints it. A failed clone or a lease reclaimed meanwhile is an error.
// When the timeout runs out the lease stays queued: it prints the lease
// and exits simQueuedExit, and acquiring again picks up the same lease.
func waitForSim(cmd *cobra.Command, runtimeDir, leaseID, behind string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
		if err != nil {
			return err
		}
		pool := snapshot.State.Simulators
		lease, found := findSimLease(pool, leaseID)
		switch {
		case !found:
			return fmt.Errorf("simulator lease %s was reclaimed: its holder ended", leaseID)
		case lease.Status == state.SimHeld:
			return printJSON(cmd.OutOrStdout(), heldSim{Status: "held", LeaseID: lease.LeaseID, UDID: lease.UDID, Name: lease.Name})
		case lease.Status == state.SimFailed:
			return fmt.Errorf("simulator lease %s failed: %s", leaseID, lease.Error)
		}
		if ahead := pool.Behind(leaseID); ahead != "" {
			behind = ahead
		}
		if time.Now().After(deadline) {
			queued := map[string]string{"status": "queued", "lease_id": leaseID, "lease_status": string(lease.Status)}
			where := string(lease.Status)
			if behind != "" {
				queued["behind"] = behind
				where += " behind " + behind
			}
			if err := printJSON(cmd.OutOrStdout(), queued); err != nil {
				return err
			}
			return exitCodeError{code: simQueuedExit, msg: fmt.Sprintf(
				"no simulator within %s: lease %s is still %s and keeps its place in the queue; "+
					"run `polaris sim acquire --wait` again to keep waiting", timeout, leaseID, where)}
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-time.After(simPollInterval):
		}
	}
}

func findSimLease(pool state.SimulatorPool, leaseID string) (state.SimLease, bool) {
	for _, lease := range pool.Leases {
		if lease.LeaseID == leaseID {
			return lease, true
		}
	}
	return state.SimLease{}, false
}

func newSimReleaseCmd(app *App) *cobra.Command {
	var order, agentID, stage string
	cmd := &cobra.Command{
		Use:   "release [lease]",
		Short: cmdmeta.Short("sim", "release"),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				leaseID := strings.TrimSpace(args[0])
				if err := checkID("lease", leaseID, leaseIDPattern); err != nil {
					return err
				}
				return sendAgentControl(app, cmd, loop.ControlCommand{Action: "sim-release", LeaseID: leaseID})
			}
			holder, err := resolveSimHolder(order, agentID, stage)
			if err != nil {
				return err
			}
			return releaseHeldSims(app, cmd, holder)
		},
	}
	holderFlags(cmd, &order, &agentID, &stage)
	return cmd
}

// releaseHeldSims releases every lease the holder has, queued or held,
// and prints {"released": [lease IDs]}. Holding none releases nothing.
func releaseHeldSims(app *App, cmd *cobra.Command, holder simHolder) error {
	runtimeDir, err := app.RuntimeDir()
	if err != nil {
		return err
	}
	snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
	if err != nil {
		return err
	}
	released := []string{}
	var errs []error
	for _, lease := range snapshot.State.Simulators.Leases {
		if !holder.holds(lease) {
			continue
		}
		ack, err := loop.SendControl(cmd.Context(), runtimeDir, loop.ControlCommand{Action: "sim-release", LeaseID: lease.LeaseID}, controlWait)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("release %s: %w", lease.LeaseID, err))
		case ack.Status == "error":
			errs = append(errs, fmt.Errorf("release %s: %s", lease.LeaseID, ack.Message))
		default:
			released = append(released, lease.LeaseID)
		}
	}
	if err := printJSON(cmd.OutOrStdout(), map[string][]string{"released": released}); err != nil {
		return err
	}
	return errors.Join(errs...)
}

func newSimMineCmd(app *App) *cobra.Command {
	var order, agentID, stage string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "mine",
		Short: cmdmeta.Short("sim", "mine"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			holder, err := resolveSimHolder(order, agentID, stage)
			if err != nil {
				return err
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
			if err != nil {
				return err
			}
			pool := snapshot.State.Simulators
			for _, lease := range pool.Leases {
				if !holder.holds(lease) {
					continue
				}
				if lease.Status != state.SimHeld {
					where := string(lease.Status)
					if behind := pool.Behind(lease.LeaseID); behind != "" {
						where += " behind " + behind
					}
					return fmt.Errorf("simulator not held by %s/%s: lease %s is %s; wait for it with `polaris sim acquire --wait`",
						holder.orderID, holder.name(), lease.LeaseID, where)
				}
				if asJSON {
					return printJSON(cmd.OutOrStdout(), heldSim{Status: "held", LeaseID: lease.LeaseID, UDID: lease.UDID, Name: lease.Name})
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", lease.UDID, lease.Name)
				return err
			}
			return fmt.Errorf("simulator not held by %s/%s; acquire one with `polaris sim acquire --wait`", holder.orderID, holder.name())
		},
	}
	holderFlags(cmd, &order, &agentID, &stage)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print {status, lease_id, udid, name}")
	return cmd
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
