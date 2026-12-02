package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/startup"
	"github.com/spf13/cobra"
)

// App holds loaded configuration and validation state, shared across all subcommands.
type App struct {
	Config     config.Config
	Validation config.ValidationResult
	projectDir string // resolved once in PersistentPreRunE
	// CallerWD is the working directory polaris was invoked from, captured
	// before PersistentPreRunE changes into the project directory. Commands
	// resolve relative file arguments against it.
	CallerWD string
	// Build is what the root package embedded into the binary.
	Build Build
}

// NewRootCmd builds the cobra command tree with a shared *App populated in PersistentPreRunE.
func NewRootCmd(build Build) *cobra.Command {
	return newRootCmd(&App{Build: build})
}

// newRootCmd builds the command tree around app, which PersistentPreRunE
// populates. Tests pass their own app to inspect it.
func newRootCmd(app *App) *cobra.Command {
	var projectDirFlag string
	var showVersion bool

	root := &cobra.Command{
		Use:           "polaris",
		Short:         "Open-source AI coding framework",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showVersion {
				return runVersion(app)
			}
			return cmd.Help()
		},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if showVersion || rootSubcommandName(cmd) == "version" {
				return nil
			}
			dir, err := resolveProjectDir(projectDirFlag)
			if err != nil {
				return err
			}
			app.projectDir = dir
			callerWD, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("get current directory: %w", err)
			}
			app.CallerWD = callerWD
			if err := os.Chdir(dir); err != nil {
				return fmt.Errorf("change to project directory %s: %w", dir, err)
			}
			// The legacy check must run before the scaffold, or a legacy repo
			// would get a default .polaris/config.toml and never see the error.
			if err := checkLegacyLayout(rootSubcommandName(cmd), dir); err != nil {
				return err
			}
			// migrate works on the legacy layout itself; loading config here
			// would read defaults and report diagnostics unrelated to it.
			if rootSubcommandName(cmd) == "migrate" {
				return nil
			}
			if rootSubcommandName(cmd) == "start" {
				if err := startup.EnsureProjectStructure(".", os.Stderr); err != nil {
					return err
				}
			}
			loaded, validation, err := config.Load(config.DefaultConfigPath)
			if err != nil {
				return err
			}
			app.Config = loaded
			app.Validation = validation
			return reportConfigDiagnostics(os.Stderr, rootSubcommandName(cmd), validation)
		},
	}
	root.PersistentFlags().StringVar(&projectDirFlag, "project-dir", "", "project directory (default: current directory, env: POLARIS_PROJECT_DIR)")
	root.Flags().BoolVar(&showVersion, "version", false, "Print polaris version")

	root.AddCommand(
		newStartCmd(app),
		newVersionCmd(app),
		newSkillsCmd(app),
		newSchemaCmd(app),
		newStatusCmd(app),
		newWorktreeCmd(app),
		newEventCmd(app),
		newResetCmd(app),
		newMigrateCmd(app),
		newProofCmd(app),
		newEnforceCmd(app),
		newAgentCmd(app),
		newSimCmd(app),
		newIssueCmd(app),
		newOrderCmd(app),
		newSessionHostCmd(app),
		newJobCmd(app),
		newJobRunnerCmd(app),
	)

	return root
}

// errLegacyLayout is returned when a project still has only the pre-layout
// .polaris.toml config.
var errLegacyLayout = errors.New("found legacy .polaris.toml; Polaris now reads .polaris/config.toml. Run `polaris migrate` to preview, then `polaris migrate --apply`.")

// legacyCheckedCommands are the top-level commands that refuse to run on a
// project still on the legacy layout. version, migrate, schema and worktree
// are deliberately absent: they must keep working during migration (worktree
// hook is the Claude Code PreToolUse hook).
var legacyCheckedCommands = map[string]bool{
	"start":  true,
	"status": true,
	"reset":  true,
	"event":  true,
	"skills": true,
	"proof":  true,
}

// checkLegacyLayout returns errLegacyLayout when command is gated and the
// project at projectDir has a legacy .polaris.toml but no .polaris/config.toml.
func checkLegacyLayout(command, projectDir string) error {
	if !legacyCheckedCommands[command] {
		return nil
	}
	layout := paths.New(projectDir)
	if !fileExists(layout.LegacyConfig) || fileExists(layout.Config) {
		return nil
	}
	return errLegacyLayout
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// resolveProjectDir returns an absolute project directory from flag > env > cwd.
// The loop sets POLARIS_PROJECT_DIR for agent sessions, whose working
// directory is a worktree, so their polaris calls reach the main project's
// .polaris/. An explicit --project-dir still wins.
func resolveProjectDir(flag string) (string, error) {
	dir := flag
	if dir == "" {
		dir = os.Getenv("POLARIS_PROJECT_DIR")
	}
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("get current directory: %w", err)
		}
		return cwd, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve project directory %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("project directory %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("project directory %s: not a directory", abs)
	}
	return abs, nil
}

// rootSubcommandName walks up to the command directly below root and returns
// its name.  For top-level commands this is just cmd.Name(); for nested
// subcommands (e.g. "worktree create") it returns the first-level parent.
func rootSubcommandName(cmd *cobra.Command) string {
	for cmd.HasParent() && cmd.Parent().HasParent() {
		cmd = cmd.Parent()
	}
	return cmd.Name()
}
