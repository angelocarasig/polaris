package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/job"
	"github.com/spf13/cobra"
)

// jobWaitDefault is how long `job wait` waits: under one 10-minute Bash
// call.
const jobWaitDefault = 9 * time.Minute

// Exit codes of `polaris job wait`.
const (
	jobExitDone    = 0
	jobExitFailed  = 1
	jobExitRunning = 3
)

// newJobCmd builds `polaris job`: long commands that outlive the one Bash
// call that starts them, run detached and waited on in later calls.
func newJobCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "job",
		Short: cmdmeta.Short("job"),
	}
	cmd.AddCommand(
		newJobRunCmd(app),
		newJobWaitCmd(app),
		newJobStatusCmd(app),
		newJobStopCmd(app),
		newJobListCmd(app),
	)
	return cmd
}

// jobsDir is the caller's jobs directory, $POLARIS_SCRATCH/jobs. Until
// every session has a scratch directory, an agent falls back to its own,
// and any other caller to one under the system temp directory.
func jobsDir(app *App) (string, error) {
	if scratch := strings.TrimSpace(os.Getenv("POLARIS_SCRATCH")); scratch != "" {
		return filepath.Join(scratch, "jobs"), nil
	}
	orderID := strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID"))
	agentID := strings.TrimSpace(os.Getenv("POLARIS_AGENT_ID"))
	if orderID != "" && agentID != "" && checkID("order", orderID, plainIDPattern) == nil && checkID("agent", agentID, agentIDPattern) == nil {
		if runtimeDir, err := app.RuntimeDir(); err == nil {
			return filepath.Join(agent.AgentDir(runtimeDir, orderID, agentID), "scratch", "jobs"), nil
		}
	}
	return filepath.Join(os.TempDir(), "polaris-scratch", "jobs"), nil
}

// jobWaitExit is the exit code of a wait that saw info.
func jobWaitExit(info job.Info) int {
	switch info.Status {
	case job.StatusDone:
		return jobExitDone
	case job.StatusRunning:
		return jobExitRunning
	default:
		return jobExitFailed
	}
}

// jobResult is what run, wait and stop print: the contract's fields.
type jobResult struct {
	Name     string     `json:"name"`
	Status   job.Status `json:"status"`
	ExitCode *int       `json:"exit_code,omitempty"`
	Log      string     `json:"log"`
	TimedOut bool       `json:"timed_out,omitempty"`
	Stopped  bool       `json:"stopped,omitempty"`
	Error    string     `json:"error,omitempty"`
	Tail     *string    `json:"tail,omitempty"`
}

func resultOf(info job.Info, withTail bool) jobResult {
	r := jobResult{Name: info.Name, Status: info.Status, ExitCode: info.ExitCode, Log: info.Log, TimedOut: info.TimedOut, Stopped: info.Stopped, Error: info.Error}
	if withTail {
		t := job.WithTail(info).Tail
		r.Tail = &t
	}
	return r
}

func newJobRunCmd(app *App) *cobra.Command {
	var name string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run --name <name> [--timeout <d>] -- <command> [args...]",
		Short: cmdmeta.Short("job", "run"),
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := jobsDir(app)
			if err != nil {
				return err
			}
			callerWD, err := app.callerDir()
			if err != nil {
				return err
			}
			exe, err := app.PolarisBinaryPath()
			if err != nil {
				return err
			}
			info, err := job.Start(dir, job.Spec{Name: strings.TrimSpace(name), Command: args, Dir: callerWD, Timeout: timeout}, exe, os.Environ())
			if err != nil {
				return err
			}
			if err := printJSON(cmd.OutOrStdout(), resultOf(info, info.Status != job.StatusRunning)); err != nil {
				return err
			}
			if info.Status == job.StatusFailed {
				return exitCodeError{code: jobExitFailed, msg: fmt.Sprintf("job %s failed to start: %s", info.Name, info.Error)}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Job name (required)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Kill the job when it runs longer (default: no limit)")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func newJobWaitCmd(app *App) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wait <name>",
		Short: cmdmeta.Short("job", "wait"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := jobsDir(app)
			if err != nil {
				return err
			}
			info, err := job.Wait(cmd.Context(), dir, strings.TrimSpace(args[0]), timeout)
			if err != nil {
				return err
			}
			if err := printJSON(cmd.OutOrStdout(), resultOf(info, true)); err != nil {
				return err
			}
			if code := jobWaitExit(info); code != jobExitDone {
				return exitCodeError{code: code}
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", jobWaitDefault, "How long to wait")
	return cmd
}

func newJobStatusCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status <name>",
		Short: cmdmeta.Short("job", "status"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := jobsDir(app)
			if err != nil {
				return err
			}
			info, err := job.Read(dir, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			return printJSON(cmd.OutOrStdout(), info)
		},
	}
}

func newJobStopCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <name>",
		Short: cmdmeta.Short("job", "stop"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := jobsDir(app)
			if err != nil {
				return err
			}
			info, err := job.Stop(cmd.Context(), dir, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			return printJSON(cmd.OutOrStdout(), resultOf(info, true))
		},
	}
}

func newJobListCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: cmdmeta.Short("job", "list"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := jobsDir(app)
			if err != nil {
				return err
			}
			infos, err := job.List(dir)
			if err != nil {
				return err
			}
			return printJSON(cmd.OutOrStdout(), infos)
		},
	}
}

// newJobRunnerCmd is the hidden command a job runs under, detached from
// the caller. Like the session host, it skips the project setup every
// other command does.
func newJobRunnerCmd(_ *App) *cobra.Command {
	return &cobra.Command{
		Use:                job.RunnerCommand + " --dir <job dir> [--timeout <d>] -- <command> [args...]",
		Short:              "Run a polaris job detached from its caller",
		Hidden:             true,
		DisableFlagParsing: true,
		PersistentPreRunE:  func(*cobra.Command, []string) error { return nil },
		RunE: func(_ *cobra.Command, args []string) error {
			if code := job.RunnerMain(args); code != 0 {
				return fmt.Errorf("job runner exited with status %d", code)
			}
			return nil
		},
	}
}
