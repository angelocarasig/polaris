package loop

import (
	"log/slog"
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
	localtracker "github.com/angelocarasig/polaris/tracker/local"
	"github.com/angelocarasig/polaris/worktree"
)

type noOpWorktree struct{}

func (noOpWorktree) Create(string, ...worktree.CreateOpts) error   { return nil }
func (noOpWorktree) Merge(string, ...worktree.MergeOpts) error     { return nil }
func (noOpWorktree) MergeRemoteBranch(string) error                { return nil }
func (noOpWorktree) Cleanup(string, ...worktree.CleanupOpts) error { return nil }
func (noOpWorktree) HasUnmergedCommits(string) (bool, error)       { return false, nil }

// defaultTracker returns the project's tracker: the local todos.md tracker.
// Phase 30 selects Linear here when [tracker.linear] is set.
func defaultTracker(projectDir string, _ config.Config) tracker.Tracker {
	return localtracker.New(paths.New(projectDir))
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
