package main

import (
	"fmt"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/internal/timeline"
	"github.com/angelocarasig/polaris/loop"
	"github.com/spf13/cobra"
)

// newOrderCmd builds `polaris order`: what a driver does to its order as a
// whole.
func newOrderCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "order",
		Short: cmdmeta.Short("order"),
	}
	cmd.AddCommand(newOrderReadyCmd(app), newOrderTimelineCmd(app))
	return cmd
}

// newOrderTimelineCmd prints Polaris's own account of an order, read from
// the runtime directory alone, so it works inside an agent session and
// without polaris start.
func newOrderTimelineCmd(app *App) *cobra.Command {
	var order string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "timeline",
		Short: cmdmeta.Short("order", "timeline"),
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
			t, err := timeline.Build(runtimeDir, orderID, app.Config.Enforce)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), t)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), timeline.Markdown(t))
			return err
		},
	}
	orderFlag(cmd, &order)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON instead of markdown")
	return cmd
}

func newOrderReadyCmd(app *App) *cobra.Command {
	var order string
	cmd := &cobra.Command{
		Use:   "ready",
		Short: cmdmeta.Short("order", "ready"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			orderID, err := resolveOrder(order)
			if err != nil {
				return err
			}
			return sendAgentControl(app, cmd, loop.ControlCommand{Action: "order-ready", OrderID: orderID})
		},
	}
	orderFlag(cmd, &order)
	return cmd
}
