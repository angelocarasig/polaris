package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/loop"
	"github.com/spf13/cobra"
)

// controlWait is how long an agent command waits for the loop's answer.
const controlWait = 60 * time.Second

// watchSaveWait is how long watch waits for the loop to save its token.
const watchSaveWait = 10 * time.Second

// newAgentCmd builds `polaris agent`: the driver's only way to act on its
// order's agents. Commands that change anything send the loop a control
// command and print its ack as JSON, so the loop stays the single writer.
func newAgentCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent",
		Short: cmdmeta.Short("agent"),
	}
	cmd.AddCommand(
		newAgentSpawnCmd(app),
		newAgentStatusCmd(app),
		newAgentSteerCmd(app),
		newAgentStopCmd(app),
		newAgentWatchCmd(app),
		newAgentMergeCmd(app),
		newAgentDiscardCmd(app),
		newAgentReportCmd(app),
	)
	return cmd
}

// orderFlag adds --order, defaulting to $POLARIS_ORDER_ID.
func orderFlag(cmd *cobra.Command, order *string) {
	cmd.Flags().StringVar(order, "order", "", "Order ID (default: $POLARIS_ORDER_ID)")
}

// resolveOrder returns the order ID from --order or $POLARIS_ORDER_ID. It
// refuses an ID that is not a plain name, so none can reach a path.
func resolveOrder(order string) (string, error) {
	id := firstNonEmpty(order, os.Getenv("POLARIS_ORDER_ID"))
	if id == "" {
		return "", errors.New("order not set: pass --order, or run inside an order session (POLARIS_ORDER_ID)")
	}
	return id, checkID("order", id, plainIDPattern)
}

// sendAgentControl sends control to the loop, prints its ack as JSON and
// returns the loop's refusal as an error.
func sendAgentControl(app *App, cmd *cobra.Command, control loop.ControlCommand) error {
	runtimeDir, err := app.RuntimeDir()
	if err != nil {
		return err
	}
	// The loop records an agent's spawner and checks who reopens it.
	control.Caller = strings.TrimSpace(os.Getenv("POLARIS_AGENT_ID"))
	ack, err := loop.SendControl(cmd.Context(), runtimeDir, control, controlWait)
	if err != nil {
		return err
	}
	if err := printJSON(cmd.OutOrStdout(), ack); err != nil {
		return err
	}
	if ack.Status == "error" {
		return errors.New(ack.Message)
	}
	return nil
}

func printJSON(out io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func newAgentSpawnCmd(app *App) *cobra.Command {
	var order, role, skill, model, effort, notesFile, branch, id, goal, reportFormat string
	var criteria, inputs, constraints, scope []string
	var allowMarkdown bool
	cmd := &cobra.Command{
		Use:   "spawn",
		Short: cmdmeta.Short("agent", "spawn"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			if agentID := strings.TrimSpace(id); agentID != "" {
				if err := checkID("agent", agentID, agentIDPattern); err != nil {
					return err
				}
			}
			callerWD, err := app.callerDir()
			if err != nil {
				return err
			}
			var notes string
			if strings.TrimSpace(notesFile) != "" {
				data, err := os.ReadFile(resolveAgainst(callerWD, strings.TrimSpace(notesFile)))
				if err != nil {
					return fmt.Errorf("read brief notes: %w", err)
				}
				notes = string(data)
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-spawn", OrderID: orderID, AgentID: strings.TrimSpace(id), Role: strings.TrimSpace(role),
				Skill: strings.TrimSpace(skill), Model: strings.TrimSpace(model), Effort: strings.TrimSpace(effort),
				Branch: strings.TrimSpace(branch), Goal: strings.TrimSpace(goal), AllowMarkdown: allowMarkdown,
				Criteria: criteria, Inputs: splitInputs(inputs, callerWD), Constraints: constraints, Scope: scope,
				ReportFormat: strings.TrimSpace(reportFormat), Notes: notes,
			})
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().StringVar(&role, "role", "", "Agent role, such as student or tester")
	cmd.Flags().StringVar(&skill, "skill", "", "Skill the agent runs")
	cmd.Flags().StringVar(&model, "model", "", "Model the agent runs on (default: the role's, from [agents.roles.<role>] or built in)")
	cmd.Flags().StringVar(&effort, "effort", "", "Reasoning effort: low, medium or high (default: the role's, from [agents.roles.<role>])")
	cmd.Flags().StringVar(&branch, "branch", "order", "order to work on the order branch, sub for a sub-branch in a worktree of its own")
	cmd.Flags().StringVar(&id, "id", "", "Agent ID (default: <role>-<n>)")
	cmd.Flags().StringVar(&goal, "goal", "", "The condition the agent works toward")
	cmd.Flags().StringArrayVar(&criteria, "criterion", nil, "A success criterion; repeat for each")
	cmd.Flags().StringArrayVar(&inputs, "input", nil, "A path the agent reads first, such as an earlier report; repeat for each")
	cmd.Flags().StringArrayVar(&constraints, "constraint", nil, "Something the agent must not do; repeat for each")
	cmd.Flags().StringArrayVar(&scope, "scope", nil, "A file or area the agent works in; repeat for each")
	cmd.Flags().StringVar(&reportFormat, "report-format", "", "What the report holds (default: a summary with each criterion met or not)")
	cmd.Flags().StringVar(&notesFile, "brief", "", "A file whose text the brief ends with, as notes")
	cmd.Flags().BoolVar(&allowMarkdown, "allow-markdown", false, "Let the agent create new markdown files")
	for _, name := range []string{"role", "skill", "goal"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

// splitInputs returns the --input values with any value that holds several
// paths split into them. A value that names an existing path stays whole,
// so a path with a space in it survives. Otherwise it is split on commas
// and newlines, and each part that is not a path itself on whitespace,
// taking the longest run of words that names an existing path each time.
// A part that cannot be read as existing paths throughout is kept as it is.
func splitInputs(values []string, callerWD string) []string {
	exists := func(p string) bool {
		_, err := os.Stat(resolveAgainst(callerWD, p))
		return err == nil
	}
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if exists(value) {
			out = append(out, value)
			continue
		}
		for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if exists(part) {
				out = append(out, part)
				continue
			}
			if paths, ok := splitOnSpaces(part, exists); ok {
				out = append(out, paths...)
				continue
			}
			out = append(out, part)
		}
	}
	return out
}

// splitOnSpaces reads part as existing paths separated by whitespace,
// taking the longest run of words that exists each time. ok is false when
// some words name no existing path.
func splitOnSpaces(part string, exists func(string) bool) (paths []string, ok bool) {
	words := strings.Fields(part)
	for i := 0; i < len(words); {
		taken := 0
		for j := len(words); j > i; j-- {
			if candidate := strings.Join(words[i:j], " "); exists(candidate) {
				paths = append(paths, candidate)
				taken = j - i
				break
			}
		}
		if taken == 0 {
			return nil, false
		}
		i += taken
	}
	return paths, true
}

func newAgentStatusCmd(app *App) *cobra.Command {
	var order string
	cmd := &cobra.Command{
		Use:   "status [id]",
		Short: cmdmeta.Short("agent", "status"),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			statuses, err := agent.Read(runtimeDir, orderID)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				return printJSON(cmd.OutOrStdout(), statuses)
			}
			for _, s := range statuses {
				if s.ID == strings.TrimSpace(args[0]) {
					return printJSON(cmd.OutOrStdout(), s)
				}
			}
			return fmt.Errorf("agent %q not found in order %s", args[0], orderID)
		},
	}
	orderFlag(cmd, &order)
	return cmd
}

func newAgentSteerCmd(app *App) *cobra.Command {
	var order string
	cmd := &cobra.Command{
		Use:   "steer <id> <message>",
		Short: cmdmeta.Short("agent", "steer"),
		Args:  exactTrimmedArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-steer", OrderID: orderID, AgentID: strings.TrimSpace(args[0]), Prompt: strings.TrimSpace(args[1]),
			})
		},
	}
	orderFlag(cmd, &order)
	return cmd
}

func newAgentStopCmd(app *App) *cobra.Command {
	var order, reason string
	cmd := &cobra.Command{
		Use:   "stop <id>",
		Short: cmdmeta.Short("agent", "stop"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-stop", OrderID: orderID, AgentID: strings.TrimSpace(args[0]), Prompt: strings.TrimSpace(reason),
			})
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().StringVar(&reason, "reason", "", "Why the agent is stopped")
	return cmd
}

func newAgentWatchCmd(app *App) *cobra.Command {
	var order, sinceToken string
	var only []string
	var first, longest time.Duration
	cmd := &cobra.Command{
		Use:   "watch",
		Short: cmdmeta.Short("agent", "watch"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			// An agent watching keeps its own token; the driver keeps the
			// order's. --since overrides the saved one.
			watcher := strings.TrimSpace(os.Getenv("POLARIS_AGENT_ID"))
			var since *agent.Token
			if strings.TrimSpace(sinceToken) != "" {
				since, err = agent.DecodeToken(sinceToken)
			} else {
				since, err = agent.ReadSavedToken(runtimeDir, orderID, watcher)
			}
			if err != nil {
				return err
			}
			read := func() ([]agent.Status, error) { return agent.Read(runtimeDir, orderID, only...) }
			// Wake on each state write, so an agent's change ends the wait at
			// once. Without the watcher, the watch still rechecks on its own.
			wake, stopWake, err := agent.WatchSnapshot(runtimeDir)
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: state watch unavailable (%v); checking every %v\n", err, agent.WakeRecheck)
				wake, stopWake = make(chan struct{}), func() {}
			}
			defer stopWake()
			result, err := agent.Watch(cmd.Context(), read, agent.SystemClock{}, wake, first, longest, since)
			if err != nil {
				return err
			}
			// The loop keeps the token for the next watch. Failing to save it
			// costs only the backoff, so it does not fail the watch.
			save := loop.ControlCommand{Action: "agent-watched", OrderID: orderID, AgentID: watcher, Value: result.Token}
			ack, err := loop.SendControl(cmd.Context(), runtimeDir, save, watchSaveWait)
			if err == nil && ack.Status == "error" {
				err = errors.New(ack.Message)
			}
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: watch token not saved (%v); pass --since to the next watch\n", err)
			}
			return printJSON(cmd.OutOrStdout(), result)
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().DurationVar(&first, "min", 30*time.Second, "First call's wait")
	cmd.Flags().DurationVar(&longest, "max", agent.MaxWait, "Longest wait of one call, at most 9m")
	cmd.Flags().StringVar(&sinceToken, "since", "", "The token the last watch printed, to carry on from it")
	cmd.Flags().StringArrayVar(&only, "agent", nil, "Watch only this agent; repeat for each (default: all the order's agents)")
	return cmd
}

func newAgentDiscardCmd(app *App) *cobra.Command {
	var order string
	var force, reject bool
	cmd := &cobra.Command{
		Use:   "discard <id>",
		Short: cmdmeta.Short("agent", "discard"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-discard", OrderID: orderID, AgentID: strings.TrimSpace(args[0]), Force: force, Reject: reject,
			})
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().BoolVar(&force, "force", false, "Drop the worktree's uncommitted changes too")
	cmd.Flags().BoolVar(&reject, "reject", false, "Reject a done agent's unmerged work and discard it")
	return cmd
}

func newAgentMergeCmd(app *App) *cobra.Command {
	var order string
	cmd := &cobra.Command{
		Use:   "merge <id>",
		Short: cmdmeta.Short("agent", "merge"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-merge", OrderID: orderID, AgentID: strings.TrimSpace(args[0]),
			})
		},
	}
	orderFlag(cmd, &order)
	return cmd
}

func newAgentReportCmd(app *App) *cobra.Command {
	var order, id, summary string
	var blocked bool
	cmd := &cobra.Command{
		Use:   "report",
		Short: cmdmeta.Short("agent", "report"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			agentID := firstNonEmpty(id, os.Getenv("POLARIS_AGENT_ID"))
			if agentID == "" {
				return errors.New("agent not set: run inside an agent session (POLARIS_AGENT_ID) or pass --id")
			}
			if err := checkID("agent", agentID, agentIDPattern); err != nil {
				return err
			}
			callerWD, err := app.callerDir()
			if err != nil {
				return err
			}
			data, err := os.ReadFile(resolveAgainst(callerWD, strings.TrimSpace(summary)))
			if err != nil {
				return fmt.Errorf("read summary: %w", err)
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			// The report lives with the order's handover documents, beside
			// the agent's brief, where it outlives the agent's worktree.
			reportPath := agent.ReportPath(runtimeDir, orderID, agentID)
			if err := filex.WriteFileAtomic(reportPath, data); err != nil {
				return fmt.Errorf("store report: %w", err)
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{
				Action: "agent-report", OrderID: orderID, AgentID: agentID, ReportPath: reportPath, Blocked: blocked,
			})
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().StringVar(&id, "id", "", "Agent ID (default: $POLARIS_AGENT_ID)")
	cmd.Flags().StringVar(&summary, "summary", "", "The report: what the agent did and found")
	cmd.Flags().BoolVar(&blocked, "blocked", false, "The agent cannot go on without the driver")
	_ = cmd.MarkFlagRequired("summary")
	return cmd
}
