package loop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
	"github.com/angelocarasig/polaris/tracker"
	lineartracker "github.com/angelocarasig/polaris/tracker/linear"
	localtracker "github.com/angelocarasig/polaris/tracker/local"
	"github.com/angelocarasig/polaris/worktree"
)

type noOpWorktree struct{}

func (noOpWorktree) Create(string, ...worktree.CreateOpts) error   { return nil }
func (noOpWorktree) Merge(string, ...worktree.MergeOpts) error     { return nil }
func (noOpWorktree) MergeRemoteBranch(string) error                { return nil }
func (noOpWorktree) Cleanup(string, ...worktree.CleanupOpts) error { return nil }
func (noOpWorktree) HasUnmergedCommits(string) (bool, error)       { return false, nil }
func (noOpWorktree) Head(string) (string, error)                   { return "", nil }
func (noOpWorktree) CommitAll(string, string) (string, error)      { return "", nil }
func (noOpWorktree) BranchExists(string) bool                      { return false }
func (noOpWorktree) DeleteBranch(string) error                     { return nil }
func (noOpWorktree) RemoveWorktree(string) error                   { return nil }

// defaultTracker returns the project's tracker: Linear when [tracker.linear]
// names a team or project, else the local todos.md tracker. Linear's API key
// is read from the environment here, so only the loop needs it.
func defaultTracker(projectDir string, cfg config.Config, logger *slog.Logger) (tracker.Tracker, error) {
	linear := cfg.Tracker.Linear
	if !linear.Enabled() {
		return localtracker.New(paths.New(projectDir)), nil
	}
	key := strings.TrimSpace(os.Getenv(linear.APIKeyEnv))
	if key == "" {
		return nil, fmt.Errorf("%s not set; [tracker.linear] needs it (create a personal API key at linear.app/settings/api)", linear.APIKeyEnv)
	}
	client := &lineartracker.Client{
		BaseURL: lineartracker.DefaultBaseURL,
		HTTP:    &http.Client{Timeout: linearRequestTimeout},
		APIKey:  key,
	}
	return lineartracker.New(client, lineartracker.Options{
		Team:           linear.Team,
		Project:        linear.Project,
		Label:          linear.Label,
		EligibleStates: linear.EligibleStates,
		States:         linear.States,
		Logger:         logger,
	}), nil
}

// linearRequestTimeout bounds one Linear request.
const linearRequestTimeout = 30 * time.Second

// StartTracker builds the project's tracker for `polaris start` and checks it
// can serve the loop. A missing Linear key or a key Linear rejects is fatal.
// A Linear team without the Merging and Rework states only warns: orders
// still run, but can't be approved or sent back.
func StartTracker(ctx context.Context, projectDir string, cfg config.Config, logger *slog.Logger) (tracker.Tracker, error) {
	tr, err := defaultTracker(projectDir, cfg, logger)
	if err != nil {
		return nil, err
	}
	linear, ok := tr.(*lineartracker.Tracker)
	if !ok {
		return tr, nil
	}
	missing, err := linear.MissingApprovalStates(ctx)
	switch {
	case errors.Is(err, tracker.ErrUnauthorized):
		return nil, err
	case err != nil:
		logger.Warn("could not check Linear workflow states", "error", err)
	case len(missing) > 0:
		logger.Warn("approval needs custom Linear states Merging and Rework", "missing", missing)
	}
	return tr, nil
}

// failedTracker stands in for a tracker that could not be built, so every
// call reports why.
type failedTracker struct{ err error }

func (f failedTracker) ListEligible(context.Context) ([]tracker.Issue, error) { return nil, f.err }
func (f failedTracker) Get(context.Context, []string) ([]tracker.Issue, error) {
	return nil, f.err
}
func (f failedTracker) Transition(context.Context, tracker.Ref, tracker.IssueState) error {
	return f.err
}
func (f failedTracker) UpsertWorkpad(context.Context, tracker.Ref, string) error { return f.err }
func (f failedTracker) AttachLink(context.Context, tracker.Ref, string, string) error {
	return f.err
}

func defaultDependencies(projectDir, runtimeDir, polarisBin string, cfg config.Config, logger *slog.Logger, sink dispatcher.SessionEventSink, tr tracker.Tracker) Dependencies {
	resolver := skill.Resolver{SearchPaths: cfg.Skills.Paths}
	local := dispatcher.NewProcessDispatcher(dispatcher.ProcessDispatcherConfig{
		ProjectDir:    projectDir,
		RuntimeDir:    runtimeDir,
		PolarisBin:    polarisBin,
		SkillResolver: resolver,
		RuntimeKind:   "process",
		Sink:          sink,
		ProviderConfigs: dispatcher.ProviderConfigs{
			Claude: dispatcher.ProviderConfig{
				Path: cfg.Agents.Claude.Path,
				Args: cfg.Agents.Claude.Args,
			},
			Codex: dispatcher.ProviderConfig{
				Path: cfg.Agents.Codex.Path,
				Args: cfg.Agents.Codex.Args,
			},
		},
	})
	runtimes := map[string]loopruntime.Runtime{
		"process": loopruntime.NewProcessRuntime(local, runtimeDir, cfg.Runtime.Process.MaxConcurrent),
	}
	if runtimeEnabled(cfg.AvailableRuntimes(), "sprites") {
		spriteName := strings.TrimSpace(cfg.Runtime.Sprites.SpriteName)
		if spriteName == "" {
			logger.Warn("sprites runtime unavailable: sprite_name not set")
		} else {
			sd := dispatcher.NewSpritesDispatcher(dispatcher.SpritesDispatcherConfig{
				ProjectDir:    projectDir,
				RuntimeDir:    runtimeDir,
				PolarisBin:    polarisBin,
				SkillResolver: resolver,
				SpriteName:    spriteName,
				Token:         cfg.Runtime.Sprites.Token(),
				GitToken:      cfg.Runtime.Sprites.GitToken(),
				Sink:          sink,
			})
			r := loopruntime.NewDispatcherRuntime("sprites", sd, runtimeDir)
			r.SetMaxConcurrent(cfg.Runtime.Sprites.MaxConcurrent)
			runtimes["sprites"] = r
		}
	}

	wtApp, _ := worktree.NewApp()
	var wt WorktreeManager
	if wtApp != nil {
		wtApp.CmdPrefix = "polaris worktree"
		wtApp.Quiet = true
		wt = wtApp
	} else {
		wt = noOpWorktree{}
	}
	return Dependencies{
		Runtimes:       runtimes,
		Worktree:       wt,
		Tracker:        tr,
		Mise:           mise.NewBuilder(projectDir, cfg, tr),
		Monitor:        monitor.NewMonitor(runtimeDir),
		Now:            time.Now,
		OrdersFile:     filepath.Join(runtimeDir, "orders.json"),
		OrdersNextFile: filepath.Join(runtimeDir, "orders-next.json"),
		StatusFile:     filepath.Join(runtimeDir, "status.json"),
	}
}

func runtimeEnabled(available []string, kind string) bool {
	kind = stringx.Normalize(kind)
	for _, runtime := range available {
		if stringx.Normalize(runtime) == kind {
			return true
		}
	}
	return false
}
