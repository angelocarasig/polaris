package loop

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
)

func TestRegistryErrorResilience(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	cfg := config.DefaultConfig()
	registryErr := errors.New("task type discovery failed: network error")

	l := &Loop{
		projectDir:  projectDir,
		runtimeDir:  runtimeDir,
		config:      cfg,
		registry:    taskreg.NewFromSkills(nil),
		registryErr: registryErr,
		deps: Dependencies{
			Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
			Worktree:   &fakeWorktree{},
			Tracker:    &fakeTracker{},
			Mise:       &fakeMise{},
			Monitor:    fakeMonitor{},
			Registry:   taskreg.NewFromSkills(nil),
			Now:        time.Now,
			StatusFile: filepath.Join(runtimeDir, "status.json"),
		},
		state: StateRunning,
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{},
			adoptedTargets:     map[string]string{},
		},
		cmds: cmdProcessor{
			processedIDs: map[string]struct{}{},
		},
	}

	// First failure: skips cycle, no error.
	ready, err := l.runCycleMaintenance(context.Background())
	if err != nil {
		t.Fatalf("first failure should not return error, got: %v", err)
	}
	if ready {
		t.Fatal("first failure should not be ready")
	}
	if l.registryFailCount != 1 {
		t.Fatalf("registryFailCount = %d, want 1", l.registryFailCount)
	}

	// Second failure: skips cycle, no error.
	ready, err = l.runCycleMaintenance(context.Background())
	if err != nil {
		t.Fatalf("second failure should not return error, got: %v", err)
	}
	if ready {
		t.Fatal("second failure should not be ready")
	}
	if l.registryFailCount != 2 {
		t.Fatalf("registryFailCount = %d, want 2", l.registryFailCount)
	}

	// Third failure: returns fatal error.
	ready, err = l.runCycleMaintenance(context.Background())
	if err == nil {
		t.Fatal("third failure should return fatal error")
	}
	if !strings.Contains(err.Error(), "task type discovery failed") {
		t.Fatalf("expected registry error, got: %v", err)
	}
}

func TestRegistryErrorResetOnRebuild(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Create a valid skill so discoverRegistry succeeds.
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	skillDir := filepath.Join(homeDir, ".polaris", "skills", "execute")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("create skill dir: %v", err)
	}
	content := "---\nname: execute\ndescription: Execute tasks\npolaris:\n  schedule: \"When ready\"\n---\n# Execute\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Skills.Paths = []string{"~/.polaris/skills"}

	l := &Loop{
		projectDir:        projectDir,
		runtimeDir:        runtimeDir,
		config:            cfg,
		registry:          taskreg.NewFromSkills(nil),
		registryErr:       errors.New("transient error"),
		registryFailCount: 2,
		deps: Dependencies{
			Mise: &fakeMise{},
			Now:  time.Now,
		},
		events: event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
	}

	l.rebuildRegistry()

	if l.registryErr != nil {
		t.Fatalf("registryErr should be nil after rebuild, got: %v", l.registryErr)
	}
	if l.registryFailCount != 0 {
		t.Fatalf("registryFailCount should be 0 after rebuild, got: %d", l.registryFailCount)
	}
}

func TestPrepareOrdersDropsIncomingUnknownTaskTypes(t *testing.T) {
	// Simulate: the scheduler proposes orders with both known and unknown
	// task types, as ALE-10's drive stage was when the user's library
	// lacked drive. Promotion creates the known one and drops the unknown
	// one, loudly: a promotion.failed event names the order, its stage and
	// the missing skill, the next scheduler is told, and the snapshot warns
	// until a later promotion resolves every stage.
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{
			{ID: "execute-1", Title: "execute task", Stages: []orderx.CompactStage{{Do: "execute", With: "claude", Model: "opus"}}},
			{ID: "deploy-1", Title: "deploy task", Stages: []orderx.CompactStage{{Do: "deploy", With: "claude", Model: "opus"}}},
		},
	})

	cfg := config.DefaultConfig()

	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     cfg,
		registry:   testLoopRegistry(),
		logger:     slog.New(slog.NewTextHandler(os.Stderr, nil)),
		events:     event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
		deps: Dependencies{
			Runtimes:       map[string]loopruntime.Runtime{"process": newMockRuntime()},
			Worktree:       &fakeWorktree{},
			Tracker:        &fakeTracker{},
			Mise:           &fakeMise{},
			Monitor:        fakeMonitor{},
			Now:            time.Now,
			OrdersFile:     ordersPath,
			OrdersNextFile: filepath.Join(runtimeDir, "orders-next.json"),
			StatusFile:     filepath.Join(runtimeDir, "status.json"),
		},
		state: StateRunning,
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{},
			adoptedTargets:     map[string]string{},
		},
		cmds: cmdProcessor{
			processedIDs: map[string]struct{}{},
		},
	}

	brief := mise.Brief{}
	result, shouldContinue, err := l.prepareOrdersForCycle(brief, false)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if !shouldContinue {
		t.Fatal("expected cycle to continue")
	}
	// The unknown deploy order should have been dropped.
	for _, order := range result.Orders {
		if order.ID == "deploy-1" {
			t.Fatal("deploy-1 should have been dropped (unknown task type)")
		}
	}
	// The known execute order should survive.
	found := false
	for _, order := range result.Orders {
		if order.ID == "execute-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("execute-1 should still be in orders, got: %+v", result.Orders)
	}

	events, err := os.ReadFile(filepath.Join(runtimeDir, "loop-events.ndjson"))
	if err != nil {
		t.Fatalf("loop events: %v", err)
	}
	var failed string
	for _, line := range strings.Split(string(events), "\n") {
		if strings.Contains(line, `"promotion.failed"`) {
			failed = line
		}
	}
	for _, want := range []string{"deploy-1", "stage 1", "deploy"} {
		if !strings.Contains(failed, want) {
			t.Fatalf("promotion.failed = %q, want it to name %q", failed, want)
		}
	}
	if !strings.Contains(l.lastPromotionError, "deploy-1") || !strings.Contains(l.lastPromotionError, "deploy") {
		t.Fatalf("next schedule prompt's promotion error = %q, want the dropped order and skill", l.lastPromotionError)
	}
	l.publishState()
	if warnings := l.State().Warnings; !anyContains(warnings, "deploy-1") {
		t.Fatalf("snapshot warnings = %q, want one naming deploy-1", warnings)
	}

	// A later promotion whose stages all resolve clears the warning.
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{
		Orders: []orderx.CompactOrder{
			{ID: "execute-2", Title: "execute task", Stages: []orderx.CompactStage{{Do: "execute", With: "claude", Model: "opus"}}},
		},
	})
	if _, _, err := l.prepareOrdersForCycle(brief, false); err != nil {
		t.Fatalf("second prepareOrdersForCycle: %v", err)
	}
	l.publishState()
	if warnings := l.State().Warnings; anyContains(warnings, "deploy-1") {
		t.Fatalf("snapshot warnings = %q after a clean promotion, want the dropped-stage warning gone", warnings)
	}
}

func TestPrepareOrdersDoesNotRenormalizeExistingOrders(t *testing.T) {
	// Simulate: existing orders include one whose task type is unknown.
	// Existing orders were normalized at promotion and are canonical, so
	// cycle preparation leaves them alone; only auditOrders (on registry
	// rebuild) drops orders whose stages no longer resolve.
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")

	orders := OrdersFile{
		GeneratedAt: time.Now().UTC(),
		Orders: []Order{
			{ID: "execute-1", Title: "execute task", Status: OrderStatusActive, Stages: []Stage{
				{TaskKey: "execute", Skill: "execute", Provider: "claude", Model: "opus", Status: StageStatusPending},
			}},
			{ID: "bogus-1", Title: "bogus task", Status: OrderStatusActive, Stages: []Stage{
				{TaskKey: "bogus", Skill: "bogus", Provider: "claude", Model: "opus", Status: StageStatusPending},
			}},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	cfg := config.DefaultConfig()

	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     cfg,
		registry:   testLoopRegistry(),
		logger:     slog.New(slog.NewTextHandler(os.Stderr, nil)),
		events:     event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
		deps: Dependencies{
			Runtimes:       map[string]loopruntime.Runtime{"process": newMockRuntime()},
			Worktree:       &fakeWorktree{},
			Tracker:        &fakeTracker{},
			Mise:           &fakeMise{},
			Monitor:        fakeMonitor{},
			Now:            time.Now,
			OrdersFile:     ordersPath,
			OrdersNextFile: filepath.Join(runtimeDir, "orders-next.json"),
			StatusFile:     filepath.Join(runtimeDir, "status.json"),
		},
		state: StateRunning,
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{},
			adoptedTargets:     map[string]string{},
		},
		cmds: cmdProcessor{
			processedIDs: map[string]struct{}{},
		},
	}

	brief := mise.Brief{}
	result, shouldContinue, err := l.prepareOrdersForCycle(brief, false)
	if err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if !shouldContinue {
		t.Fatal("expected cycle to continue")
	}
	ids := make(map[string]bool, len(result.Orders))
	for _, order := range result.Orders {
		ids[order.ID] = true
	}
	if !ids["execute-1"] || !ids["bogus-1"] || len(ids) != 2 {
		t.Fatalf("orders = %+v, want execute-1 and bogus-1 unchanged", result.Orders)
	}
}

func TestEnsureSkillFreshExistingSkill(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     config.DefaultConfig(),
		registry:   testLoopRegistry(),
		deps: Dependencies{
			Mise: &fakeMise{},
			Now:  time.Now,
		},
	}

	if !l.ensureSkillFresh("execute") {
		t.Fatal("ensureSkillFresh should return true for existing skill")
	}
}

func TestEnsureSkillFreshMissingSkill(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Skills.Paths = []string{"~/.polaris/skills"}

	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     cfg,
		registry:   testLoopRegistry(),
		events:     event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
		deps: Dependencies{
			Mise: &fakeMise{},
			Now:  time.Now,
		},
	}

	// "nonexistent" is not in the registry and not on disk.
	if l.ensureSkillFresh("nonexistent") {
		t.Fatal("ensureSkillFresh should return false for missing skill")
	}
}

func TestDiffRegistryKeys(t *testing.T) {
	old := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "x"}},
		{Name: "deploy", Path: "/skills/deploy", Frontmatter: skill.Frontmatter{Schedule: "x"}},
	})
	new := taskreg.NewFromSkills([]skill.SkillMeta{
		{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "x"}},
		{Name: "staging", Path: "/skills/staging", Frontmatter: skill.Frontmatter{Schedule: "x"}},
	})

	diff := diffRegistryKeys(old, new)

	if len(diff.Added) != 1 || diff.Added[0] != "staging" {
		t.Fatalf("Added = %v, want [staging]", diff.Added)
	}
	if len(diff.Removed) != 1 || diff.Removed[0] != "deploy" {
		t.Fatalf("Removed = %v, want [deploy]", diff.Removed)
	}
}

func TestAuditOrdersPreservesScheduleOrderWhenScheduleTaskTypeMissing(t *testing.T) {
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	orders := OrdersFile{
		Orders: []Order{
			{
				ID:     "schedule",
				Status: OrderStatusActive,
				Stages: []Stage{
					{
						TaskKey:  "schedule",
						Skill:    "schedule",
						Provider: "claude",
						Model:    "claude-opus-5-5",
						Status:   StageStatusPending,
					},
				},
			},
			{
				ID:     "bogus-order",
				Status: OrderStatusActive,
				Stages: []Stage{
					{
						TaskKey:  "bogus",
						Skill:    "bogus",
						Provider: "claude",
						Model:    "claude-opus-5-5",
						Status:   StageStatusPending,
					},
				},
			},
		},
	}
	if err := writeOrdersAtomic(ordersPath, orders); err != nil {
		t.Fatalf("write orders: %v", err)
	}

	reg := taskreg.NewFromSkills([]skill.SkillMeta{
		{
			Name:        "execute",
			Path:        "/skills/execute",
			Frontmatter: skill.Frontmatter{Schedule: "When ready"},
		},
	})

	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     config.DefaultConfig(),
		registry:   reg,
		events:     event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
		logger:     slog.New(slog.DiscardHandler),
		deps: Dependencies{
			Now:        time.Now,
			OrdersFile: ordersPath,
		},
	}

	if err := l.loadOrBootstrapCanonical(); err != nil {
		t.Fatalf("loadOrBootstrapCanonical: %v", err)
	}
	l.auditOrders()

	updated, err := readOrders(ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if len(updated.Orders) != 1 || updated.Orders[0].ID != "schedule" {
		t.Fatalf("expected only preserved schedule order, got %#v", updated.Orders)
	}
}
