package main

import (
	"github.com/angelocarasig/polaris/cmdmeta"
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
	cmd.AddCommand(newOrderReadyCmd(app))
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
