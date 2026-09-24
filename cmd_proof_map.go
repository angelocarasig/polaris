package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/featuremap"
	"github.com/spf13/cobra"
)

// checkoutRoot is the checkout skills work in: the session's worktree, or
// the git checkout polaris was called from.
func (a *App) checkoutRoot(ctx context.Context) (string, error) {
	if worktree := strings.TrimSpace(os.Getenv("POLARIS_WORKTREE")); worktree != "" {
		return worktree, nil
	}
	dir, err := a.callerDir()
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("%s is not in a git checkout: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// resolveFeatureMap returns the feature map's path relative to root:
// configured when set, else the one *screens.json file root tracks; ""
// when it tracks none.
func resolveFeatureMap(ctx context.Context, configured, root string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	out, err := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "-z", "--", "*screens.json").Output()
	if err != nil {
		return "", fmt.Errorf("list tracked feature maps in %s: %w", root, err)
	}
	var found []string
	for _, path := range strings.Split(string(out), "\x00") {
		if path != "" {
			found = append(found, path)
		}
	}
	switch len(found) {
	case 0:
		return "", nil
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("several feature maps are tracked (%s): set [proof] feature_map in .polaris/config.toml", strings.Join(found, ", "))
	}
}

// featureMapPath returns the project's feature map path relative to its
// checkout, or "" when it has none.
func (a *App) featureMapPath(ctx context.Context) (string, error) {
	root, err := a.checkoutRoot(ctx)
	if err != nil {
		return "", err
	}
	return resolveFeatureMap(ctx, a.Config.Proof.FeatureMap, root)
}

// readFeatureMap reads the map at flagPath, relative to the caller, or
// else the project's feature map in its checkout. It returns the path
// shown to the user with the map.
func (a *App) readFeatureMap(ctx context.Context, flagPath string) (string, featuremap.Map, error) {
	if flagPath != "" {
		dir, err := a.callerDir()
		if err != nil {
			return "", featuremap.Map{}, err
		}
		m, err := featuremap.Read(resolveAgainst(dir, flagPath))
		return flagPath, m, err
	}
	root, err := a.checkoutRoot(ctx)
	if err != nil {
		return "", featuremap.Map{}, err
	}
	rel, err := resolveFeatureMap(ctx, a.Config.Proof.FeatureMap, root)
	if err != nil {
		return "", featuremap.Map{}, err
	}
	if rel == "" {
		return "", featuremap.Map{}, errors.New("no feature map: set [proof] feature_map in .polaris/config.toml, or track a screens.json file")
	}
	m, err := featuremap.Read(filepath.Join(root, filepath.FromSlash(rel)))
	return rel, m, err
}

func newProofMapCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "map",
		Short: cmdmeta.Short("proof", "map"),
	}
	cmd.AddCommand(newProofMapPathCmd(app), newProofMapCheckCmd(app))
	return cmd
}

// mapStep is one step of `polaris proof map path --json`.
type mapStep struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Trigger string `json:"trigger"`
	Gesture string `json:"gesture"`
	// Title is the reached screen's title, to check the screen against.
	Title string `json:"title"`
}

func newProofMapPathCmd(app *App) *cobra.Command {
	var from, mapPath string
	var allowSystem, asJSON bool
	cmd := &cobra.Command{
		Use:   "path <screen>",
		Short: cmdmeta.Short("proof", "map", "path"),
		Args:  exactTrimmedArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, m, err := app.readFeatureMap(cmd.Context(), mapPath)
			if err != nil {
				return err
			}
			if from == "" {
				if from, err = m.Start(); err != nil {
					return err
				}
			}
			to := strings.TrimSpace(args[0])
			path, err := m.Path(from, to, featuremap.PathOptions{AllowSystem: allowSystem})
			if err != nil {
				return err
			}
			steps := make([]mapStep, 0, len(path))
			for _, e := range path {
				node, _ := m.Node(e.To)
				steps = append(steps, mapStep{From: e.From, To: e.To, Trigger: e.Trigger, Gesture: e.Gesture, Title: node.Title})
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), struct {
					Map   string    `json:"map"`
					From  string    `json:"from"`
					To    string    `json:"to"`
					Steps []mapStep `json:"steps"`
				}{rel, from, to, steps})
			}
			start, _ := m.Node(from)
			end, _ := m.Node(to)
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "From %s (%s) to %s (%s), %d steps:\n", from, start.Title, to, end.Title, len(steps))
			for i, s := range steps {
				fmt.Fprintf(w, "%d. %s: %s → %s (%s)\n", i+1, s.Gesture, s.Trigger, s.To, s.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Screen to start from (default: the map's start)")
	cmd.Flags().BoolVar(&allowSystem, "allow-system", false, "Also take steps that need something outside the app")
	cmd.Flags().StringVar(&mapPath, "map", "", "Feature map file (default: [proof] feature_map, or the one tracked *screens.json)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return cmd
}

func newProofMapCheckCmd(app *App) *cobra.Command {
	var mapPath string
	cmd := &cobra.Command{
		Use:   "check",
		Short: cmdmeta.Short("proof", "map", "check"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rel, m, err := app.readFeatureMap(cmd.Context(), mapPath)
			if err != nil {
				return err
			}
			start, err := m.Start()
			if err != nil {
				start = "none (pass --from to path)"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %d screens, %d edges, start %s\n", rel, len(m.Nodes), len(m.Edges), start)
			return nil
		},
	}
	cmd.Flags().StringVar(&mapPath, "map", "", "Feature map file (default: [proof] feature_map, or the one tracked *screens.json)")
	return cmd
}
