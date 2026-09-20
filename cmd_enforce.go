package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/spf13/cobra"
)

// errNoRatchetBase is returned when the ratchet has no commit to compare with.
var errNoRatchetBase = errors.New("base commit not set: pass --base, or --order (default $POLARIS_ORDER_ID) for an order with a delivery branch")

// newEnforceCmd builds `polaris enforce`: the hooks Polaris installs in
// agent sessions and the quick-fix ratchet.
func newEnforceCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enforce",
		Short: cmdmeta.Short("enforce"),
	}
	cmd.AddCommand(newEnforceHookCmd(app), newEnforceRatchetCmd(app), newEnforceCommitsCmd(app))
	return cmd
}

func newEnforceHookCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "hook <event>",
		Short: cmdmeta.Short("enforce", "hook"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			h := enforce.Hook{Config: app.Config.Enforce, Getenv: os.Getenv, RuntimeDir: runtimeDir}
			return h.Run(cmd.Context(), strings.TrimSpace(args[0]), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}

func newEnforceCommitsCmd(app *App) *cobra.Command {
	var base, orderID string
	cmd := &cobra.Command{
		Use:   "commits",
		Short: cmdmeta.Short("enforce", "commits"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, base, err := enforceDirAndBase(app, base, orderID)
			if err != nil {
				return err
			}
			findings, err := enforce.CheckCommits(cmd.Context(), dir, base)
			if err != nil {
				return err
			}
			for _, f := range findings {
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s: %s\n", shortCommit(f.SHA), f.Subject, f.Problem)
			}
			switch len(findings) {
			case 0:
				return nil
			case 1:
				return fmt.Errorf("commits: 1 commit since base %s breaks the commit rules; reword it", shortCommit(base))
			}
			return fmt.Errorf("commits: %d commits since base %s break the commit rules; reword them", len(findings), shortCommit(base))
		},
	}
	cmd.Flags().StringVar(&base, "base", "", "Commit to check from (default: the order's base commit)")
	cmd.Flags().StringVar(&orderID, "order", "", "Order whose base commit to check from (default: $POLARIS_ORDER_ID)")
	return cmd
}

// enforceDirAndBase returns the directory an enforce check runs in (the
// session's worktree, else the caller's directory) and the commit it
// compares with: base, else the order's base commit.
func enforceDirAndBase(app *App, base, orderID string) (string, string, error) {
	runtimeDir, err := app.RuntimeDir()
	if err != nil {
		return "", "", err
	}
	dir := strings.TrimSpace(os.Getenv("POLARIS_WORKTREE"))
	if dir == "" {
		if dir, err = app.callerDir(); err != nil {
			return "", "", err
		}
	}
	base = strings.TrimSpace(base)
	if base == "" {
		if orderID == "" {
			orderID = strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID"))
		}
		if base, err = orderBaseSHA(runtimeDir, strings.TrimSpace(orderID)); err != nil {
			return "", "", err
		}
	}
	return dir, base, nil
}

func newEnforceRatchetCmd(app *App) *cobra.Command {
	var base, orderID string
	cmd := &cobra.Command{
		Use:   "ratchet",
		Short: cmdmeta.Short("enforce", "ratchet"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, base, err := enforceDirAndBase(app, base, orderID)
			if err != nil {
				return err
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			r := enforce.Ratchet{
				Patterns:     app.Config.Enforce.Ratchet,
				Dir:          dir,
				BaselinePath: filepath.Join(runtimeDir, "ratchet.json"),
			}
			report, err := r.Check(cmd.Context(), base)
			if err != nil {
				return err
			}
			report.Write(cmd.OutOrStdout())
			if !report.Failed() {
				return nil
			}
			rose := 0
			for _, res := range report.Results {
				if res.Current > res.Base {
					rose++
				}
			}
			noun := "patterns"
			if rose == 1 {
				noun = "pattern"
			}
			return fmt.Errorf("ratchet: %d %s rose since base %s; remove the new occurrences by fixing their cause", rose, noun, shortCommit(base))
		},
	}
	cmd.Flags().StringVar(&base, "base", "", "Commit to compare with (default: the order's base commit)")
	cmd.Flags().StringVar(&orderID, "order", "", "Order whose base commit to compare with (default: $POLARIS_ORDER_ID)")
	return cmd
}

// orderBaseSHA is the base commit canonical state records for the order.
func orderBaseSHA(runtimeDir, orderID string) (string, error) {
	if orderID == "" {
		return "", errNoRatchetBase
	}
	snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
	if err != nil {
		return "", err
	}
	order, ok := snapshot.State.Orders[orderID]
	if !ok {
		return "", fmt.Errorf("order %q not found in canonical state", orderID)
	}
	if order.Delivery == nil || strings.TrimSpace(order.Delivery.BaseSHA) == "" {
		return "", fmt.Errorf("order %q has no base commit", orderID)
	}
	return order.Delivery.BaseSHA, nil
}

func shortCommit(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
