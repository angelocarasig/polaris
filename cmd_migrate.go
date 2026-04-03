package main

import (
	"fmt"
	"io"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/internal/migrate"
	"github.com/angelocarasig/polaris/worktree"
	"github.com/spf13/cobra"
)

func newMigrateCmd(app *App) *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: cmdmeta.Short("migrate"),
		Long: "Convert a project from the legacy layout (.polaris.toml, .agents/, brain/, .worktrees/)\n" +
			"to the self-contained .polaris/ layout. Without --apply it only prints the plan.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runMigrate(cmd.OutOrStdout(), app.projectDir, apply)
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "Execute the migration plan instead of only printing it")
	return cmd
}

func runMigrate(w io.Writer, root string, apply bool) error {
	// The first plan only reads: plan mode must not write, and a project
	// with nothing to migrate must not gain a lock file.
	plan, err := planMigration(root, false)
	if err != nil {
		return err
	}
	if len(plan.Steps) == 0 {
		fmt.Fprintln(w, "Nothing to migrate: the project already uses the .polaris/ layout.")
		return nil
	}
	if !apply {
		writeMigrationPlan(w, root, plan)
		fmt.Fprintln(w, "\nDry run: nothing was changed. Run `polaris migrate --apply` to execute this plan.")
		return nil
	}

	// Hold the instance lock for the whole apply so no loop starts midway,
	// and re-plan under it: the project may have changed, and the lock file
	// itself now exists in .polaris/state/.
	lock, err := migrate.LockInstance(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if plan, err = planMigration(root, true); err != nil {
		return err
	}
	if len(plan.Steps) == 0 {
		fmt.Fprintln(w, "Nothing to migrate: the project already uses the .polaris/ layout.")
		return nil
	}
	writeMigrationPlan(w, root, plan)

	mover := &worktree.App{Root: root, Quiet: true}
	fmt.Fprintln(w, "\nApplying:")
	n := 0
	err = migrate.Apply(root, plan.Steps, mover, func(s migrate.MigrationStep) {
		n++
		fmt.Fprintf(w, "  done %3d. %s\n", n, s)
	})
	if err != nil {
		return fmt.Errorf("migration stopped after %d of %d steps: %w; rerun `polaris migrate` to see what remains",
			n, len(plan.Steps), err)
	}

	again, err := planMigration(root, true)
	if err != nil {
		return fmt.Errorf("verify migration: %w", err)
	}
	if len(again.Steps) > 0 {
		return fmt.Errorf("migration applied but %d step(s) remain; rerun `polaris migrate` to see them", len(again.Steps))
	}
	fmt.Fprintf(w, "\nMigrated %d step(s). The project now uses the .polaris/ layout.\n", n)
	return nil
}

// planMigration scans and plans root. locked says the caller holds the
// instance lock, which then does not count as held.
func planMigration(root string, locked bool) (migrate.Result, error) {
	scan := migrate.ScanProject
	if locked {
		scan = migrate.ScanProjectLocked
	}
	sc, err := scan(root)
	if err != nil {
		return migrate.Result{}, err
	}
	return migrate.Plan(sc)
}

func writeMigrationPlan(w io.Writer, root string, plan migrate.Result) {
	fmt.Fprintf(w, "Migration plan for %s (%d steps):\n\n", root, len(plan.Steps))
	for i, s := range plan.Steps {
		fmt.Fprintf(w, "  %3d. %s\n", i+1, s)
	}
	if len(plan.Warnings) == 0 {
		return
	}
	fmt.Fprintln(w, "\nWarnings:")
	for _, warning := range plan.Warnings {
		fmt.Fprintf(w, "  - %s\n", warning)
	}
}
