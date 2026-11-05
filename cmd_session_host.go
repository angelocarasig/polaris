package main

import (
	"fmt"

	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/spf13/cobra"
)

// newSessionHostCmd is the hidden command Polaris starts each local agent
// session under, so the agent outlives a restart of Polaris. It runs in the
// agent's working directory, so it skips the project setup every other
// command does.
func newSessionHostCmd(_ *App) *cobra.Command {
	return &cobra.Command{
		Use:                dispatcher.SessionHostCommand + " --dir <session dir> -- <agent> [args...]",
		Short:              "Run an agent session detached from polaris start",
		Hidden:             true,
		DisableFlagParsing: true,
		PersistentPreRunE:  func(*cobra.Command, []string) error { return nil },
		RunE: func(_ *cobra.Command, args []string) error {
			if code := dispatcher.SessionHostMain(args); code != 0 {
				return fmt.Errorf("session host exited with status %d", code)
			}
			return nil
		},
	}
}
