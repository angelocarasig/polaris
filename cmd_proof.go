package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/proof"
	"github.com/spf13/cobra"
)

// errNoSession is returned by proof commands that need an order but run
// outside an agent session, where POLARIS_ORDER_ID is unset.
var errNoSession = errors.New("POLARIS_ORDER_ID is not set: run inside a Polaris session")

// newProofCmd builds `polaris proof`. Its subcommands are called by agents
// and write only proof files, never canonical state.
func newProofCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proof",
		Short: cmdmeta.Short("proof"),
	}
	cmd.AddCommand(
		newProofAddCmd(app),
		newProofListCmd(app),
		newProofConfigCmd(app),
		newProofMapCmd(app),
	)
	return cmd
}

func newProofAddCmd(app *App) *cobra.Command {
	var kind, title, caption, metaJSON, stage string
	cmd := &cobra.Command{
		Use:   "add <file>",
		Short: cmdmeta.Short("proof", "add"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orderID := strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID"))
			if orderID == "" {
				return errNoSession
			}
			k, err := proof.ParseKind(kind)
			if err != nil {
				return err
			}
			if strings.TrimSpace(title) == "" {
				return errors.New("--title is required")
			}
			callerWD, err := app.callerDir()
			if err != nil {
				return err
			}
			source := resolveAgainst(callerWD, strings.TrimSpace(args[0]))
			if err := proof.ValidateSource(k, source); err != nil {
				return err
			}

			ignore := []string{source}
			meta := map[string]any{}
			if metaJSON != "" {
				m, metaPath, err := readProofMeta(metaJSON, callerWD, cmd.InOrStdin())
				if err != nil {
					return err
				}
				meta = m
				if metaPath != "" {
					ignore = append(ignore, metaPath)
				}
			}

			worktree := strings.TrimSpace(os.Getenv("POLARIS_WORKTREE"))
			if worktree == "" {
				worktree = callerWD
			}
			sha, dirty, err := proof.Stamp(cmd.Context(), worktree, ignore...)
			if err != nil {
				return fmt.Errorf("stamp proof commit: %w", err)
			}
			if dirty {
				meta["dirty"] = true
			}
			if len(meta) == 0 {
				meta = nil
			}
			if !cmd.Flags().Changed("stage") {
				stage = os.Getenv("POLARIS_TASK_KEY")
			}

			dir, err := app.proofDir(orderID)
			if err != nil {
				return err
			}
			item, err := proof.Add(proof.AddRequest{
				Dir:       dir,
				OrderID:   orderID,
				Source:    source,
				Kind:      k,
				Title:     title,
				Caption:   caption,
				Stage:     strings.TrimSpace(stage),
				SHA:       sha,
				Meta:      meta,
				AgentID:   os.Getenv("POLARIS_AGENT_ID"),
				SessionID: os.Getenv("POLARIS_SESSION_ID"),
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added proof %s (%s): %s\n", item.ID, item.Kind, filepath.Join(dir, item.File))
			if dirty {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: worktree has uncommitted changes; proof marked dirty")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Proof kind: video, screenshot, tests, perf, docs or quality")
	cmd.Flags().StringVar(&title, "title", "", "Short title shown in the PR and review UI")
	cmd.Flags().StringVar(&caption, "caption", "", "Optional caption")
	cmd.Flags().StringVar(&metaJSON, "meta-json", "", "JSON object file with kind-specific metadata, or - for stdin")
	cmd.Flags().StringVar(&stage, "stage", "", "Stage task key (default: $POLARIS_TASK_KEY)")
	_ = cmd.MarkFlagRequired("kind")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func newProofListCmd(app *App) *cobra.Command {
	var orderID string
	cmd := &cobra.Command{
		Use:   "list",
		Short: cmdmeta.Short("proof", "list"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			order := strings.TrimSpace(orderID)
			if order == "" {
				order = strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID"))
			}
			if order == "" {
				return fmt.Errorf("%w (or pass --order)", errNoSession)
			}
			dir, err := app.proofDir(order)
			if err != nil {
				return err
			}
			m, err := proof.Read(dir)
			if err != nil {
				return err
			}
			if m.OrderID == "" {
				m.OrderID = order
			}
			return writeJSON(cmd.OutOrStdout(), m)
		},
	}
	cmd.Flags().StringVar(&orderID, "order", "", "Order ID (default: $POLARIS_ORDER_ID)")
	return cmd
}

// proofConfig is the `polaris proof config --json` output, for skill scripts
// that cannot parse TOML.
type proofConfig struct {
	// IOS is the [proof.ios] config section; null when it is not configured.
	IOS      *config.IOSProofConfig `json:"ios"`
	FlowsDir string                 `json:"flows_dir"`
	// FlowsTracked says git tracks the flows folder, so flows are committed
	// on the branch; false when the project's .gitignore keeps it out, and
	// flows live only in FlowsDir.
	FlowsTracked bool    `json:"flows_tracked"`
	StateDir     string  `json:"state_dir"`
	ProofDir     *string `json:"proof_dir"`
	BaselineDir  string  `json:"baseline_dir"`
	// Remote is [github].remote, the git remote order branches push to.
	Remote string `json:"remote"`
	// Base is [github].base, the branch PRs target.
	Base string `json:"base"`
	// Enforce is [enforce]'s format and lint commands, which the auditor
	// runs over a change.
	Enforce proofEnforce `json:"enforce"`
	// OrderBase is the session order's recorded base commit; null outside
	// a session or before the order has one.
	OrderBase *string `json:"order_base"`
	// FeatureMap is the feature map's path relative to the checkout: [proof]
	// feature_map, else the one tracked *screens.json; null when there is
	// none, or several and none configured.
	FeatureMap *string `json:"feature_map"`
}

// gitTracks reports whether git in dir would track path: dir is a git
// checkout and no .gitignore rule keeps path out.
func gitTracks(ctx context.Context, dir, path string) bool {
	if exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree").Run() != nil {
		return false
	}
	// check-ignore exits 0 when path is ignored, 1 when it is not.
	err := exec.CommandContext(ctx, "git", "-C", dir, "check-ignore", "-q", "--", path).Run()
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

// proofEnforce is the part of [enforce] skill scripts run: each command
// with {files} for the files to check, and the glob limiting them.
type proofEnforce struct {
	Format     string `json:"format"`
	FormatGlob string `json:"format_glob"`
	Lint       string `json:"lint"`
	LintGlob   string `json:"lint_glob"`
}

func newProofConfigCmd(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "config",
		Short: cmdmeta.Short("proof", "config"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectDir, err := app.ProjectDir()
			if err != nil {
				return err
			}
			layout := paths.New(projectDir)
			cfg := proofConfig{
				IOS:          app.Config.Proof.IOS,
				FlowsDir:     layout.ProofFlows,
				FlowsTracked: gitTracks(cmd.Context(), projectDir, filepath.Join(layout.ProofFlows, "flow.txt")),
				StateDir:     layout.State,
				BaselineDir:  layout.ProofBaseline,
				Remote:       app.Config.GitHub.Remote,
				Base:         app.Config.GitHub.Base,
				Enforce: proofEnforce{
					Format: app.Config.Enforce.Format, FormatGlob: app.Config.Enforce.FormatGlob,
					Lint: app.Config.Enforce.Lint, LintGlob: app.Config.Enforce.LintGlob,
				},
			}
			if order := strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID")); order != "" {
				dir, err := layout.ProofState(order)
				if err != nil {
					return err
				}
				cfg.ProofDir = &dir
				// No state or no base yet is not an error: there is no
				// base to report.
				if base, err := orderBaseSHA(layout.State, order); err == nil {
					cfg.OrderBase = &base
				}
			}
			// A missing or ambiguous map is reported, not fatal: every skill
			// script reads this config, and most do not need the map.
			featureMap, err := app.featureMapPath(cmd.Context())
			switch {
			case err != nil:
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: feature_map: %v\n", err)
			case featureMap != "":
				cfg.FeatureMap = &featureMap
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), cfg)
			}
			proofDir := "(unset: POLARIS_ORDER_ID is not set)"
			if cfg.ProofDir != nil {
				proofDir = *cfg.ProofDir
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "flows_dir:    %s\n", cfg.FlowsDir)
			fmt.Fprintf(w, "flows_tracked: %t\n", cfg.FlowsTracked)
			fmt.Fprintf(w, "state_dir:    %s\n", cfg.StateDir)
			fmt.Fprintf(w, "proof_dir:    %s\n", proofDir)
			fmt.Fprintf(w, "baseline_dir: %s\n", cfg.BaselineDir)
			fmt.Fprintf(w, "remote:       %s\n", cfg.Remote)
			fmt.Fprintf(w, "base:         %s\n", cfg.Base)
			if cfg.FeatureMap != nil {
				fmt.Fprintf(w, "feature_map:  %s\n", *cfg.FeatureMap)
			} else {
				fmt.Fprintln(w, "feature_map:  (none)")
			}
			if ios := cfg.IOS; ios != nil {
				fmt.Fprintln(w, "ios:")
				fmt.Fprintf(w, "  workspace:        %s\n", ios.Workspace)
				fmt.Fprintf(w, "  project:          %s\n", ios.Project)
				fmt.Fprintf(w, "  scheme:           %s\n", ios.Scheme)
				fmt.Fprintf(w, "  bundle_id:        %s\n", ios.BundleID)
				fmt.Fprintf(w, "  golden_simulator: %s\n", ios.GoldenSimulator)
				fmt.Fprintf(w, "  signing:          %s\n", ios.Signing)
			} else if msg := iosConfigProblem(app.Validation); msg != "" {
				fmt.Fprintf(w, "ios:          (invalid: %s)\n", msg)
			} else {
				fmt.Fprintln(w, "ios:          (not configured)")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return cmd
}

// iosConfigProblem returns the message of the warning that dropped an invalid
// [proof.ios] section, or "" when there is none. The root command already
// prints every config diagnostic on stderr; this repeats it where ios would
// otherwise just read "not configured".
func iosConfigProblem(validation config.ValidationResult) string {
	for _, d := range validation.Diagnostics {
		if d.Code == config.DiagnosticCodeProofIOSInvalid {
			return d.Message
		}
	}
	return ""
}

// proofDir returns the main project's state/proof/<order> directory.
func (a *App) proofDir(order string) (string, error) {
	projectDir, err := a.ProjectDir()
	if err != nil {
		return "", err
	}
	return paths.New(projectDir).ProofState(order)
}

// callerDir returns the directory polaris was invoked from, falling back to
// the current directory when PersistentPreRunE did not record one.
func (a *App) callerDir() (string, error) {
	if a.CallerWD != "" {
		return a.CallerWD, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get current directory: %w", err)
	}
	return cwd, nil
}

// resolveAgainst makes p absolute relative to base.
func resolveAgainst(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// readProofMeta reads a JSON object from the file at arg, or from stdin when
// arg is "-". It also returns the resolved file path ("" for stdin).
func readProofMeta(arg, callerWD string, stdin io.Reader) (map[string]any, string, error) {
	var (
		data []byte
		path string
		err  error
	)
	if arg == "-" {
		data, err = io.ReadAll(stdin)
		if err != nil {
			return nil, "", fmt.Errorf("read --meta-json from stdin: %w", err)
		}
	} else {
		path = resolveAgainst(callerWD, arg)
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, "", fmt.Errorf("read --meta-json: %w", err)
		}
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, "", fmt.Errorf("--meta-json must be a JSON object: %w", err)
	}
	if meta == nil {
		return nil, "", errors.New("--meta-json must be a JSON object, got null")
	}
	return meta, path, nil
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}
