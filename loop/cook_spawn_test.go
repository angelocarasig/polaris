package loop

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/failure"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

func TestDispatchSessionFallsBackToProcess(t *testing.T) {
	tmuxRT := newMockRuntime()
	tmuxRT.dispatchErr = errors.New("tmux runtime unavailable")
	processRT := newMockRuntime()

	cfg := config.DefaultConfig()
	cfg.Runtime.Default = "tmux"

	l := New(t.TempDir(), "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{
			"tmux":    tmuxRT,
			"process": processRT,
		},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
	})

	req := loopruntime.DispatchRequest{
		Name:    "test-cook",
		Prompt:  "do something",
		Runtime: "tmux",
	}

	session, fallback, err := l.dispatchSession(context.Background(), req)
	if err != nil {
		t.Fatalf("dispatchSession should fall back to process, got error: %v", err)
	}
	if session == nil {
		t.Fatal("expected non-nil session")
	}
	if fallback.Class != AgentStartFailureClassFallback {
		t.Fatalf("fallback class = %q, want %q", fallback.Class, AgentStartFailureClassFallback)
	}
	if fallback.Recoverability != failure.FailureRecoverabilityRecoverable {
		t.Fatalf("fallback recoverability = %q, want %q", fallback.Recoverability, failure.FailureRecoverabilityRecoverable)
	}
	if fallback.RequestedRuntime != "tmux" {
		t.Fatalf("fallback requested runtime = %q, want tmux", fallback.RequestedRuntime)
	}
	if fallback.SelectedRuntime != "process" {
		t.Fatalf("fallback selected runtime = %q, want process", fallback.SelectedRuntime)
	}

	tmuxRT.mu.Lock()
	if len(tmuxRT.calls) != 1 {
		tmuxRT.mu.Unlock()
		t.Fatalf("expected 1 dispatch call to tmux runtime, got %d", len(tmuxRT.calls))
	}
	tmuxRT.mu.Unlock()

	processRT.mu.Lock()
	defer processRT.mu.Unlock()
	if len(processRT.calls) != 1 {
		t.Fatalf("expected 1 dispatch call to process runtime, got %d", len(processRT.calls))
	}
	if processRT.calls[0].Runtime != "process" {
		t.Fatalf("expected runtime to be rewritten to process, got %q", processRT.calls[0].Runtime)
	}
}

func TestDispatchSessionInvalidRuntimeIsUnrecoverable(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Runtime.Default = "tmux"
	processRT := newMockRuntime()

	l := New(t.TempDir(), "polaris", cfg, Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": processRT},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
	})

	req := loopruntime.DispatchRequest{
		Name:    "test-cook",
		Prompt:  "do something",
		Runtime: "tmux",
	}

	_, _, err := l.dispatchSession(context.Background(), req)
	if err == nil {
		t.Fatal("expected error for invalid runtime configuration")
	}
	envelope, ok := asDispatchFailureEnvelope(err)
	if !ok {
		t.Fatalf("error = %T (%v), want DispatchFailureEnvelope", err, err)
	}
	if envelope.Class != AgentStartFailureClassUnrecoverable {
		t.Fatalf("dispatch class = %q, want %q", envelope.Class, AgentStartFailureClassUnrecoverable)
	}
	if envelope.FailureClass != failure.FailureClassAgentStartUnrecoverable {
		t.Fatalf("failure class = %q, want %q", envelope.FailureClass, failure.FailureClassAgentStartUnrecoverable)
	}
	if envelope.Runtime != "tmux" {
		t.Fatalf("runtime = %q, want tmux", envelope.Runtime)
	}

	processRT.mu.Lock()
	defer processRT.mu.Unlock()
	if len(processRT.calls) != 0 {
		t.Fatalf("process runtime should not be called for invalid runtime, got %d call(s)", len(processRT.calls))
	}
}

func TestDispatchSessionProcessStartFailureIsUnrecoverable(t *testing.T) {
	processRT := newMockRuntime()
	processRT.dispatchErr = dispatcher.ProcessStartError{Cause: errors.New("binary missing")}

	l := New(t.TempDir(), "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": processRT},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
	})

	req := loopruntime.DispatchRequest{
		Name:    "test-cook",
		Prompt:  "do something",
		Runtime: "process",
	}

	_, _, err := l.dispatchSession(context.Background(), req)
	if err == nil {
		t.Fatal("expected process start failure")
	}
	envelope, ok := asDispatchFailureEnvelope(err)
	if !ok {
		t.Fatalf("error = %T (%v), want DispatchFailureEnvelope", err, err)
	}
	if envelope.Class != AgentStartFailureClassUnrecoverable {
		t.Fatalf("dispatch class = %q, want %q", envelope.Class, AgentStartFailureClassUnrecoverable)
	}
	if !loopruntime.IsProcessStartFailure(err) {
		t.Fatalf("error should carry typed process start failure, got %v", err)
	}
}

func TestSpawnCookSetsSessionEnv(t *testing.T) {
	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "env-1",
				Title:  "session env",
				Status: OrderStatusActive,
				Stages: []Stage{
					{TaskKey: "execute", Skill: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
				},
			},
		},
	}
	env := newIntegrationEnv(t, orders)
	seedCanonicalState(env.loop, orders)

	if err := env.loop.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(env.rt.calls) != 1 {
		t.Fatalf("dispatch calls = %d, want 1", len(env.rt.calls))
	}

	got := env.rt.calls[0].EnvVars
	want := map[string]string{
		"POLARIS_PROJECT_DIR": env.projectDir,
		"POLARIS_ORDER_ID":    "env-1",
		"POLARIS_STAGE_INDEX": "0",
		"POLARIS_TASK_KEY":    "execute",
		"POLARIS_SKILL_DIR":   "/skills/execute",
		"POLARIS_SCRATCH":     filepath.Join(env.projectDir, ".polaris", "state", "orders", "env-1", "stages", "0", "scratch"),
	}
	if len(got) != len(want) {
		t.Fatalf("EnvVars = %v, want %v", got, want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("EnvVars[%s] = %q, want %q", key, got[key], value)
		}
	}
	if repo, ok := got["GH_REPO"]; ok {
		t.Fatalf("GH_REPO = %q with GitHub delivery off", repo)
	}
}

// TestSpawnCookSetsGHRepoWithDelivery checks an agent session gets the
// delivery repository as GH_REPO, so its own gh calls (gh pr view, gh api
// repos/{owner}/{repo}/...) can't resolve to another remote of the checkout.
func TestSpawnCookSetsGHRepoWithDelivery(t *testing.T) {
	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "env-gh",
				Title:  "session env with delivery",
				Status: OrderStatusActive,
				Stages: []Stage{
					{TaskKey: "execute", Skill: "execute", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
				},
			},
		},
	}
	env := newIntegrationEnv(t, orders, func(ic *integrationCfg) { ic.github = newFakeGitHub() })
	seedCanonicalState(env.loop, orders)

	if err := env.loop.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(env.rt.calls) != 1 {
		t.Fatalf("dispatch calls = %d, want 1", len(env.rt.calls))
	}
	if got := env.rt.calls[0].EnvVars["GH_REPO"]; got != fakeGitHubRepo {
		t.Fatalf("GH_REPO = %q, want %q (EnvVars %v)", got, fakeGitHubRepo, env.rt.calls[0].EnvVars)
	}
}

func TestCookSessionEnvOmitsUnregisteredSkillDir(t *testing.T) {
	l := New(t.TempDir(), "polaris", config.DefaultConfig(), Dependencies{
		Runtimes: map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree: &fakeWorktree{},
		Tracker:  &fakeTracker{},
		Mise:     &fakeMise{},
		Monitor:  fakeMonitor{},
		Registry: testLoopRegistry(),
	})

	got := l.cookSessionEnv(
		dispatchCandidate{OrderID: "o", StageIndex: 2},
		Stage{TaskKey: "custom", Skill: "not-registered"},
	)
	if _, ok := got["POLARIS_SKILL_DIR"]; ok {
		t.Fatalf("POLARIS_SKILL_DIR set for unregistered skill: %v", got)
	}
	if got["POLARIS_STAGE_INDEX"] != "2" || got["POLARIS_TASK_KEY"] != "custom" || got["POLARIS_ORDER_ID"] != "o" ||
		got["POLARIS_SCRATCH"] != stageScratchDir(l.runtimeDir, "o", 2) {
		t.Fatalf("EnvVars = %v", got)
	}
}
