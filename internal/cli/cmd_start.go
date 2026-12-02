package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/lockfile"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/server"
	"github.com/angelocarasig/polaris/simulator"
	charmlog "github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

type startRuntimeLoop interface {
	Cycle(ctx context.Context) error
	Run(ctx context.Context) error
	Shutdown()
	State() loop.LoopState
}

var newStartRuntimeLoop = func(projectDir, polarisBin string, cfg config.Config, deps loop.Dependencies) startRuntimeLoop {
	return loop.New(projectDir, polarisBin, cfg, deps)
}

var openBrowserFunc = openBrowser
var launchBrowserCommandFunc = launchBrowserCommand

type startOptions struct {
	once bool
}

func newStartCmd(app *App) *cobra.Command {
	var opts startOptions
	cmd := &cobra.Command{
		Use:   "start",
		Short: cmdmeta.Short("start"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStart(cmd.Context(), app, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.once, "once", false, "Run one scheduling cycle and exit")
	return cmd
}

func runStart(ctx context.Context, app *App, opts startOptions) error {
	cwd, err := app.ProjectDir()
	if err != nil {
		return err
	}
	polarisBin, err := app.PolarisBinaryPath()
	if err != nil {
		return err
	}
	runtimeDir, err := app.RuntimeDir()
	if err != nil {
		return err
	}

	lock, err := lockfile.TryLock(filepath.Join(runtimeDir, "polaris.lock"))
	if err != nil {
		var locked *lockfile.AlreadyLockedError
		if errors.As(err, &locked) {
			return fmt.Errorf("another polaris instance is running on this project (PID %d)", locked.HolderPID)
		}
		return err
	}
	defer lock.Close()

	stateMarkerPath := filepath.Join(runtimeDir, "state.json")
	if err := statever.CheckCompatibility(stateMarkerPath); err != nil {
		return fmt.Errorf("state compatibility check failed at %s: %w", stateMarkerPath, err)
	}

	broker := server.NewSessionEventBroker()
	apiLogger := newAPILogger(os.Stderr)

	logger := slog.New(apiLogger)
	tr, err := loop.StartTracker(ctx, cwd, app.Config, logger)
	if err != nil {
		return err
	}

	gh, err := loop.StartGitHub(ctx, cwd, app.Config, logger)
	if err != nil {
		return err
	}

	deps := loop.Dependencies{
		EventSink: broker,
		Logger:    logger,
		Tracker:   tr,
	}
	if gh != nil {
		// Assigned only when set, so a project without delivery keeps a nil
		// interface rather than a typed nil client.
		deps.GitHub = gh
	}
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("find home directory for simulators: %w", err)
		}
		deps.Simulators = simulator.Simctl{DiskPath: home, DevicesDir: simulator.DevicesDir(home)}
	}
	runtimeLoop := newStartRuntimeLoop(cwd, polarisBin, app.Config, deps)
	startServer := shouldStartServer(app.Config.Server)

	apiLogger.Info("start initialized",
		"project", cwd,
		"runtime_dir", runtimeDir,
		"once", opts.once,
		"server_enabled", startServer,
	)
	if opts.once {
		apiLogger.Info("running single scheduling cycle")
		return runtimeLoop.Cycle(ctx)
	}

	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	defer runtimeLoop.Shutdown()

	var warnings []string
	for _, w := range app.Validation.Warnings() {
		warnings = append(warnings, w.Message)
	}
	if home, err := os.UserHomeDir(); err == nil {
		homes := skillHomes{home: home, project: cwd, claudeConfig: os.Getenv("CLAUDE_CONFIG_DIR")}
		for _, w := range toolWarnings(app.Config, homes) {
			apiLogger.Warn(w)
			warnings = append(warnings, w)
		}
	}

	if startServer {
		// The metrics worker measures in the background; stop it, and the
		// comment check it may be running, when the loop stops.
		trust := newMetricsSource(cwd, paths.New(cwd), app.Config, gh)
		defer trust.Close()
		go func() {
			if err := runWebServer(ctx, paths.New(cwd), app.Config, app.Build.UI, runtimeLoop, trust, warnings, broker, apiLogger.With("component", "server")); err != nil {
				apiLogger.Error("web server exited", "error", err)
			}
		}()
	} else {
		apiLogger.Info("web server disabled")
	}
	return runtimeLoop.Run(ctx)
}

// shouldStartServer determines if the web server should start.
// Enabled by default; only disabled when config explicitly sets enabled=false.
func shouldStartServer(cfg config.ServerConfig) bool {
	if cfg.Enabled != nil {
		return *cfg.Enabled
	}
	return true
}

func runWebServer(
	ctx context.Context,
	layout paths.Layout,
	cfg config.Config,
	ui fs.FS,
	provider server.LoopStateProvider,
	trust server.MetricsSource,
	warnings []string,
	broker *server.SessionEventBroker,
	logger *charmlog.Logger,
) error {
	port := cfg.Server.Port
	if port == 0 {
		port = 3000
	}
	addr, err := server.FindPort(cfg.Server.Host, port)
	if err != nil {
		return err
	}
	srv, err := server.New(server.Options{
		RuntimeDir:        layout.State,
		WorktreesDir:      layout.Worktrees,
		Addr:              addr,
		UI:                ui,
		Config:            &cfg,
		LoopStateProvider: provider,
		Metrics:           trust,
		Warnings:          warnings,
		Broker:            broker,
	})
	if err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(ctx)
	}()

	srv.WaitReady()
	displayAddr := normalizeLoopbackHost(srv.Addr())
	logger.Info("listening", "addr", displayAddr)

	url := "http://" + displayAddr
	if devURL := os.Getenv("POLARIS_BROWSER_URL"); devURL != "" {
		url = devURL
	}
	if os.Getenv("POLARIS_NO_BROWSER") != "1" {
		logger.Info("opening browser", "url", url)
		_ = openBrowserFunc(url)
	} else {
		logger.Info("browser launch skipped", "reason", "POLARIS_NO_BROWSER=1", "url", url)
	}

	return <-errCh
}

func normalizeLoopbackHost(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	ip := net.ParseIP(host)
	if ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

func newAPILogger(w io.Writer) *charmlog.Logger {
	return charmlog.NewWithOptions(w, charmlog.Options{
		Level:           charmlog.InfoLevel,
		Prefix:          "api",
		ReportTimestamp: true,
		TimeFormat:      time.RFC3339Nano,
	})
}

func openBrowser(url string) StartFailureEnvelope {
	err := launchBrowserCommandFunc(url)
	return newStartWarningOnlyEnvelope("browser launch handled as best-effort", err)
}

func launchBrowserCommand(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
