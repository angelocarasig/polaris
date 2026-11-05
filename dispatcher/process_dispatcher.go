package dispatcher

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/skill"
	wt "github.com/angelocarasig/polaris/worktree"
)

// ProcessDispatcherConfig configures a process dispatcher.
type ProcessDispatcherConfig struct {
	ProjectDir      string
	RuntimeDir      string
	PolarisBin      string
	SkillResolver   skill.Resolver
	ProviderConfigs ProviderConfigs
	RuntimeDefault  string // command template from config, empty = built-in
	RuntimeKind     string // runtime kind this dispatcher instance services
	Sink            SessionEventSink
}

// ProcessDispatcher dispatches provider sessions as direct child processes
// with bidirectional pipes. Replaces the tmux-based dispatcher.
type ProcessDispatcher struct {
	projectDir      string
	runtimeDir      string
	polarisBin      string
	skillResolver   skill.Resolver
	providerConfigs ProviderConfigs
	runtimeDefault  string
	runtimeKind     string
	sink            SessionEventSink
}

func NewProcessDispatcher(config ProcessDispatcherConfig) *ProcessDispatcher {
	return &ProcessDispatcher{
		projectDir:      strings.TrimSpace(config.ProjectDir),
		runtimeDir:      strings.TrimSpace(config.RuntimeDir),
		polarisBin:      strings.TrimSpace(config.PolarisBin),
		skillResolver:   config.SkillResolver,
		providerConfigs: config.ProviderConfigs,
		runtimeDefault:  strings.TrimSpace(config.RuntimeDefault),
		runtimeKind:     NormalizeRuntime(config.RuntimeKind),
		sink:            config.Sink,
	}
}

func (d *ProcessDispatcher) Dispatch(ctx context.Context, req DispatchRequest) (Session, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	reqRuntime := strings.TrimSpace(req.Runtime)
	if reqRuntime == "" {
		reqRuntime = d.runtimeKind
	} else {
		reqRuntime = NormalizeRuntime(reqRuntime)
	}
	if reqRuntime != d.runtimeKind {
		return nil, fmt.Errorf("runtime %q not configured", reqRuntime)
	}
	req.Runtime = reqRuntime

	worktree, err := d.resolveWorktreeForDispatch(req)
	if err != nil {
		return nil, err
	}
	req.WorktreePath = worktree

	if d.runtimeDir == "" {
		return nil, fmt.Errorf("runtime directory not set")
	}

	sessionID, err := generateSessionID(req.Name)
	if err != nil {
		return nil, fmt.Errorf("generate session ID: %w", err)
	}

	sessionDir, promptPath, stampedPath, canonicalPath, _ := sessionPaths(d.runtimeDir, sessionID)
	eventWriter, skillBundle, systemPrompt, composedPrompt, err := d.prepareSessionDir(sessionID, sessionDir, promptPath, req)
	if err != nil {
		return nil, err
	}

	controller, host, err := d.startSessionProcess(ctx, req, systemPrompt, composedPrompt, sessionID, sessionDir)
	if err != nil {
		return nil, err
	}

	session := newProcessSession(processSessionConfig{
		id:            sessionID,
		host:          host,
		eventWriter:   eventWriter,
		canonicalPath: canonicalPath,
		stampedPath:   stampedPath,
		prompt:        req.Prompt,
		warnings:      skillBundle.Warnings,
		controller:    controller,
		sink:          d.sink,
	})
	session.start(ctx)
	return session, nil
}

// Reattach follows a session an earlier Polaris started, from where that
// Polaris stopped reading its output. Its host must still run, or have
// recorded the agent's exit: a session that finished while Polaris was
// down then completes once its output is read.
func (d *ProcessDispatcher) Reattach(ctx context.Context, sessionID string) (Session, error) {
	if d.runtimeDir == "" {
		return nil, fmt.Errorf("runtime directory not set")
	}
	sessionDir, promptPath, stampedPath, canonicalPath, _ := sessionPaths(d.runtimeDir, sessionID)
	meta, err := readProcessMetadata(sessionDir)
	if err != nil {
		return nil, err
	}
	if !meta.Host {
		return nil, fmt.Errorf("session %s has no session host", sessionID)
	}
	if _, exited := readHostExit(sessionDir); !exited && !meta.Identity.Live() {
		return nil, fmt.Errorf("session host of %s not running", sessionID)
	}
	eventWriter, err := event.NewEventWriter(d.runtimeDir, sessionID)
	if err != nil {
		return nil, fmt.Errorf("create event writer: %w", err)
	}
	prompt, _ := os.ReadFile(promptPath)
	var controller *claudeController
	if _, err := os.Stat(filepath.Join(sessionDir, hostStdinEOFFile)); err != nil {
		controller = newClaudeController(hostStdinWriter{path: filepath.Join(sessionDir, hostStdinFile)})
	}
	session := newProcessSession(processSessionConfig{
		id:            sessionID,
		host:          &hostProcess{identity: meta.Identity},
		eventWriter:   eventWriter,
		canonicalPath: canonicalPath,
		stampedPath:   stampedPath,
		prompt:        string(prompt),
		controller:    controller,
		sink:          d.sink,
	})
	session.restore()
	session.start(ctx)
	return session, nil
}

// resolveWorktreeForDispatch validates or resolves the worktree path for a
// dispatch request. Primary checkout is allowed when explicitly opted in;
// otherwise we require a linked worktree.
func (d *ProcessDispatcher) resolveWorktreeForDispatch(req DispatchRequest) (string, error) {
	if req.AllowPrimaryCheckout {
		path := strings.TrimSpace(req.WorktreePath)
		if path == "" {
			path = d.projectDir
		}
		if strings.TrimSpace(path) == "" {
			return "", fmt.Errorf("project directory not set")
		}
		return path, nil
	}
	validWorktree, err := wt.ValidateLinkedCheckout(req.WorktreePath)
	if err != nil {
		return "", fmt.Errorf("worktree enforcement: %w", err)
	}
	return validWorktree, nil
}

// prepareSessionDir creates the session directory, resolves skills, composes
// prompts, and writes prompt files. Returns all artifacts needed for process
// startup.
func (d *ProcessDispatcher) prepareSessionDir(
	sessionID, sessionDir, promptPath string, req DispatchRequest,
) (*event.EventWriter, loadedSkill, string, string, error) {
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, loadedSkill{}, "", "", fmt.Errorf("create session directory: %w", err)
	}
	eventWriter, err := event.NewEventWriter(d.runtimeDir, sessionID)
	if err != nil {
		return nil, loadedSkill{}, "", "", fmt.Errorf("create event writer: %w", err)
	}

	skillBundle, err := resolveSkillBundle(d.skillResolver, req)
	if err != nil {
		return nil, loadedSkill{}, "", "", err
	}

	preamble := buildSessionPreamble()
	systemPrompt, composedPrompt := composePrompts(req.Provider, req.Prompt, preamble, skillBundle.SystemPrompt)

	if _, err := writePromptFiles(sessionDir, promptPath, req.Prompt, composedPrompt); err != nil {
		return nil, loadedSkill{}, "", "", err
	}
	return eventWriter, skillBundle, systemPrompt, composedPrompt, nil
}

// startSessionProcess builds the agent's command, queues its prompt as its
// input, starts its session host and writes metadata. The host runs the
// agent detached from Polaris; the controller steers it through the input
// file the host forwards.
func (d *ProcessDispatcher) startSessionProcess(
	ctx context.Context, req DispatchRequest,
	systemPrompt, composedPrompt, sessionID, sessionDir string,
) (*claudeController, *hostProcess, error) {
	cmd, err := d.buildCmd(req, systemPrompt)
	if err != nil {
		return nil, nil, fmt.Errorf("build command: %w", err)
	}
	// The host starts the agent; an agent binary that cannot be found
	// fails here, as a start failure, rather than in the host.
	if cmd.Err != nil {
		return nil, nil, ProcessStartError{Cause: cmd.Err}
	}

	controller, err := d.configureStdin(ctx, sessionDir, req.Provider, composedPrompt)
	if err != nil {
		return nil, nil, err
	}

	hostBin, err := d.hostBinary()
	if err != nil {
		return nil, nil, err
	}
	hostArgs := append([]string{SessionHostCommand, "--dir", sessionDir, "--", cmd.Path}, cmd.Args[1:]...)
	hostCmd := exec.Command(hostBin, hostArgs...)
	hostCmd.Dir = req.WorktreePath
	hostCmd.Env = append(buildDispatchEnv(req), "POLARIS_SESSION_ID="+sessionID)
	host, err := startHost(hostCmd, filepath.Join(sessionDir, hostLogFile))
	if err != nil {
		return nil, nil, fmt.Errorf("start process: %w", err)
	}

	if err := WriteProcessMetadata(sessionDir, sessionID, host.identity, nowUTC()); err != nil {
		_ = host.ForceKill()
		return nil, nil, fmt.Errorf("write process metadata: %w", err)
	}
	if err := writeDispatchMetadata(d.runtimeDir, sessionID, req, nowUTC()); err != nil {
		_ = host.ForceKill()
		return nil, nil, fmt.Errorf("write spawn metadata: %w", err)
	}
	return controller, host, nil
}

// hostBinary is the polaris binary that runs session hosts: this loop's own
// binary, or the running executable when none was configured.
func (d *ProcessDispatcher) hostBinary() (string, error) {
	if d.polarisBin != "" {
		return d.polarisBin, nil
	}
	bin, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("session host binary not found: %w", err)
	}
	return bin, nil
}

// configureStdin queues the session's first input in its stdin.ndjson,
// before the host starts. For Claude, it creates a controller that appends
// stream-json messages there for live steering and sends the prompt as the
// first. For other providers (codex), it writes the prompt and marks the
// input finished, so the host closes the agent's stdin after it.
func (d *ProcessDispatcher) configureStdin(
	ctx context.Context, sessionDir, provider, composedPrompt string,
) (*claudeController, error) {
	stdinPath := filepath.Join(sessionDir, hostStdinFile)
	if stringx.Normalize(provider) == "codex" {
		if err := os.WriteFile(stdinPath, []byte(composedPrompt), 0o644); err != nil {
			return nil, fmt.Errorf("write session input: %w", err)
		}
		if err := os.WriteFile(filepath.Join(sessionDir, hostStdinEOFFile), nil, 0o644); err != nil {
			return nil, fmt.Errorf("write session input end: %w", err)
		}
		return nil, nil
	}
	controller := newClaudeController(hostStdinWriter{path: stdinPath})
	if err := controller.SendMessage(ctx, composedPrompt); err != nil {
		return nil, fmt.Errorf("send initial prompt: %w", err)
	}
	return controller, nil
}

// buildCmd constructs an exec.Cmd for the provider. The session host runs
// the stamp processor on its output, so no shell pipeline is needed.
func (d *ProcessDispatcher) buildCmd(req DispatchRequest, systemPrompt string) (*exec.Cmd, error) {
	runtimeCmd := strings.TrimSpace(d.runtimeDefault)
	if runtimeCmd != "" {
		return d.buildCustomRuntimeCmd(req, runtimeCmd)
	}

	provider := stringx.Normalize(req.Provider)
	binary := d.resolveAgentBinary(provider)
	extraArgs := d.resolveExtraArgs(provider)

	switch provider {
	case "codex":
		args := codexBaseArgs(req)
		args = append(args, extraArgs...)
		return exec.Command(binary, args...), nil

	default: // claude
		args := claudeBaseArgs(req, systemPrompt)
		// Replace -p (pipe mode) with --input-format stream-json for
		// bidirectional streaming. The prompt is sent as a user message
		// through the claudeController rather than piped to stdin.
		args = replaceFlag(args, "-p", "--input-format", "stream-json")
		// The enforcement hooks run this loop's polaris binary, which only
		// exists on this machine, so they go on local sessions alone.
		if d.polarisBin != "" {
			rest, settings, err := enforcedSettings(extraArgs, d.polarisBin)
			if err != nil {
				return nil, err
			}
			args = append(args, "--settings", settings)
			extraArgs = rest
		}
		args = append(args, extraArgs...)
		return exec.Command(binary, args...), nil
	}
}

// buildCustomRuntimeCmd handles user-provided runtime command templates.
func (d *ProcessDispatcher) buildCustomRuntimeCmd(req DispatchRequest, runtimeCmd string) (*exec.Cmd, error) {
	vars := map[string]string{
		"repo":   req.WorktreePath,
		"prompt": filepath.Join(d.runtimeDir, "sessions", req.Name, "input.txt"),
		"skill":  req.Skill,
		"brief":  filepath.Join(d.runtimeDir, "mise.json"),
	}
	resolved := resolveTemplateVars(runtimeCmd, vars)
	return exec.Command("sh", "-c", resolved), nil
}

func (d *ProcessDispatcher) resolveAgentBinary(provider string) string {
	switch stringx.Normalize(provider) {
	case "codex":
		if path := strings.TrimSpace(d.providerConfigs.Codex.Path); path != "" {
			candidate := filepath.Join(filex.ExpandHome(path), "codex")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		return "codex"
	default:
		if path := strings.TrimSpace(d.providerConfigs.Claude.Path); path != "" {
			candidate := filepath.Join(filex.ExpandHome(path), "claude")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		return "claude"
	}
}

func (d *ProcessDispatcher) resolveExtraArgs(provider string) []string {
	switch stringx.Normalize(provider) {
	case "codex":
		return d.providerConfigs.Codex.Args
	default:
		return d.providerConfigs.Claude.Args
	}
}

// drainToFile reads from r and writes to the named file.
func drainToFile(r io.ReadCloser, path string) {
	if r == nil || strings.TrimSpace(path) == "" {
		return
	}
	defer r.Close()
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = io.Copy(f, r)
}

// replaceFlag removes old from args and appends the replacement key-value pair.
func replaceFlag(args []string, old string, newKey, newVal string) []string {
	out := make([]string, 0, len(args)+1)
	for _, a := range args {
		if a != old {
			out = append(out, a)
		}
	}
	return append(out, newKey, newVal)
}

var _ Dispatcher = (*ProcessDispatcher)(nil)
