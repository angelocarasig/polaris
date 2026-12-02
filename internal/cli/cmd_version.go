package cli

import (
	"fmt"
	"os"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/spf13/cobra"
)

func newVersionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: cmdmeta.Short("version"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVersion(app)
		},
	}
}

func runVersion(app *App) error {
	fmt.Fprintln(os.Stdout, currentVersion(app.Build.Version))
	return nil
}
