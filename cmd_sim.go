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
	cmd.AddCommand(newSimAcquireCmd(app), newSimReleaseCmd(app))
	return cmd
}

func newSimAcquireCmd(app *App) *cobra.Command {
	var order, agentID, stage string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "acquire",
		Short: cmdmeta.Short("sim", "acquire"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			control := loop.ControlCommand{Action: "sim-acquire", OrderID: orderID}
			if control.AgentID = firstNonEmpty(agentID, os.Getenv("POLARIS_AGENT_ID")); control.AgentID == "" {
				control.TaskKey = firstNonEmpty(stage, os.Getenv("POLARIS_TASK_KEY"))
			}
			checks := []error{checkID("order", orderID, plainIDPattern)}
			switch {
			case control.AgentID != "":
				checks = append(checks, checkID("agent", control.AgentID, agentIDPattern))
			case control.TaskKey != "":
				checks = append(checks, checkID("stage", control.TaskKey, plainIDPattern))
			default:
				checks = append(checks, errors.New("holder not set: run inside an agent or stage session, or pass --agent"))
			}
			if err := errors.Join(checks...); err != nil {
				return err
			}

			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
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
	orderFlag(cmd, &order)
	cmd.Flags().StringVar(&agentID, "agent", "", "Agent that holds the simulator (default: $POLARIS_AGENT_ID)")
	cmd.Flags().StringVar(&stage, "stage", "", "Stage that holds the simulator, outside an agent (default: $POLARIS_TASK_KEY)")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the simulator is cloned, then print its udid")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "How long --wait waits; the lease is released when it runs out")
	return cmd
}

// waitForSim reads canonical state until the lease holds its clone, then
// prints the lease. A failed clone, a lease reclaimed meanwhile, or the
// timeout is an error; the timeout releases the lease, so it does not keep
// its place in the queue.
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
			return printJSON(cmd.OutOrStdout(), map[string]string{"lease_id": lease.LeaseID, "udid": lease.UDID, "name": lease.Name})
		case lease.Status == state.SimFailed:
			return fmt.Errorf("simulator lease %s failed: %s", leaseID, lease.Error)
		}
		if ahead := pool.Behind(leaseID); ahead != "" {
			behind = ahead
		}
		if time.Now().After(deadline) {
			release := loop.ControlCommand{Action: "sim-release", LeaseID: leaseID}
			_, releaseErr := loop.SendControl(cmd.Context(), runtimeDir, release, controlWait)
			where := string(lease.Status)
			if behind != "" {
				where += ", behind " + behind
			}
			return errors.Join(fmt.Errorf("no simulator within %s (lease %s %s); released the lease", timeout, leaseID, where), releaseErr)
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
	return &cobra.Command{
		Use:   "release <lease>",
		Short: cmdmeta.Short("sim", "release"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			leaseID := strings.TrimSpace(args[0])
			if err := checkID("lease", leaseID, leaseIDPattern); err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{Action: "sim-release", LeaseID: leaseID})
		},
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
