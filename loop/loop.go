package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/monitor"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/simulator"
	"github.com/angelocarasig/polaris/skill"
	"github.com/fsnotify/fsnotify"
)

const (
	completionBufferSize = 1024
	shutdownDeadline     = 10 * time.Second
)

func New(projectDir, polarisBin string, cfg config.Config, deps Dependencies) *Loop {
	projectDir = strings.TrimSpace(projectDir)
	runtimeDir := paths.New(projectDir).State
	if deps.Logger == nil {
		deps.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if deps.Tracker == nil {
		// `polaris start` builds the tracker with StartTracker and fails
		// fast; other callers see a build error on the first tracker call.
		tr, err := defaultTracker(projectDir, cfg, deps.Logger)
		if err != nil {
			tr = failedTracker{err: err}
		}
		deps.Tracker = tr
	}
	if deps.Runtimes == nil || deps.Worktree == nil || deps.Mise == nil || deps.Monitor == nil {
		defaults := defaultDependencies(projectDir, runtimeDir, polarisBin, cfg, deps.Logger, deps.EventSink, deps.Tracker)
		if deps.Runtimes == nil {
			deps.Runtimes = defaults.Runtimes
		}
		if deps.Worktree == nil {
			deps.Worktree = defaults.Worktree
		}
		if deps.Mise == nil {
			deps.Mise = defaults.Mise
		}
		if deps.Monitor == nil {
			deps.Monitor = defaults.Monitor
		}
		if deps.Now == nil {
			deps.Now = defaults.Now
		}
		if deps.StatusFile == "" {
			deps.StatusFile = defaults.StatusFile
		}
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.OrdersFile == "" {
		deps.OrdersFile = filepath.Join(runtimeDir, "orders.json")
	}
	if deps.OrdersNextFile == "" {
		deps.OrdersNextFile = filepath.Join(runtimeDir, "orders-next.json")
	}
	if deps.StatusFile == "" {
		deps.StatusFile = filepath.Join(runtimeDir, "status.json")
	}

	registry := deps.Registry
	var registryErr error
	if len(registry.All()) == 0 {
		registry, registryErr = discoverRegistry(projectDir, cfg)
	}
	if builder, ok := deps.Mise.(*mise.Builder); ok {
		builder.TaskTypes = registryToTaskTypeSummaries(registry)
	}

	eventsWriter := event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson"))
	orderRecords := &orderRecorder{runtimeDir: runtimeDir}

	loop := &Loop{
		projectDir:   projectDir,
		runtimeDir:   runtimeDir,
		config:       cfg,
		registry:     registry,
		registryErr:  registryErr,
		deps:         deps,
		logger:       slog.New(newOrderRecordHandler(deps.Logger.Handler(), orderRecords)),
		events:       eventsWriter,
		orderRecords: orderRecords,
		state:        StateRunning, // Direct assignment; setState() is not used here to avoid logging the initial state.
		detaching:    make(chan struct{}),
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{},
			adoptedTargets:     map[string]string{},
			adoptedSessions:    []string{},
			heldCompletions:    map[string]StageResult{},
			reviewDrivers:      map[string]*cookHandle{},
			driverSteers:       map[string]*driverSteer{},
		},
		cmds: cmdProcessor{
			processedIDs: map[string]struct{}{},
		},
		completionBuf: completionBuffer{
			completions:        make(chan StageResult, completionBufferSize),
			completionOverflow: make([]StageResult, 0, completionBufferSize),
		},
		schedulerWakeResults: make(chan schedulerWakeResult, schedulerWakeResultBuffer),
		agents: agentRunner{
			handles:     map[state.AgentRef]*agentHandle{},
			retiring:    map[string]*retiringSession{},
			keptDirty:   map[string]string{},
			keptLogged:  map[string]string{},
			orphans:     map[string]time.Time{},
			resumeLater: map[state.AgentRef]*agentHandle{},
		},
		sims: simRunner{clones: map[string]simulator.Device{}, pendingDeletes: map[string]pendingDelete{}},
		cleanups: orderCleanups{
			running: map[string]bool{},
			settled: map[string]bool{},
			retryAt: map[string]time.Time{},
			results: make(chan orderCleanupReport, orderCleanupMaxRunning),
		},
		activeSummary: mise.ActiveSummary{
			ByTaskKey: map[string]int{},
			ByStatus:  map[string]int{},
			ByRuntime: map[string]int{},
		},
		recentHistory: make([]mise.HistoryItem, 0, 20),
	}
	loop.canonical = state.State{
		Orders: map[string]state.OrderNode{},
		Mode:   state.RunMode(cfg.Mode),
	}
	loop.effectLedger = reducer.NewEffectLedger()
	loop.registerTrackerEffects()
	loop.registerDeliveryEffects()
	loop.external = newExternalSyncer(deps.Tracker, deps.GitHub, cfg, deps.Now, deps.Logger)
	loop.publishState()
	return loop
}

func (l *Loop) setState(next State) {
	if l.state == next {
		return
	}
	l.logger.Info("state changed", "from", string(l.state), "to", string(next))
	l.state = next
}

func discoverRegistry(projectDir string, cfg config.Config) (taskreg.Registry, error) {
	resolver := skill.Resolver{SearchPaths: cfg.Skills.Paths}
	skills, err := resolver.ListWithMeta()
	if err != nil {
		return taskreg.NewFromSkills(nil), fmt.Errorf("task type discovery failed: %w", err)
	}
	return taskreg.NewFromSkills(skills), nil
}

func (l *Loop) rebuildRegistry() {
	oldRegistry := l.registry
	registry, err := discoverRegistry(l.projectDir, l.config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "skill.rebuild-registry: %v\n", err)
		return
	}
	l.registry = registry
	l.registryErr = nil
	l.registryFailCount = 0
	if builder, ok := l.deps.Mise.(*mise.Builder); ok {
		builder.TaskTypes = registryToTaskTypeSummaries(registry)
	}

	// Track what changed and emit events.
	diff := diffRegistryKeys(oldRegistry, registry)
	if len(diff.Added) > 0 || len(diff.Removed) > 0 {
		fmt.Fprintf(os.Stderr, "skill registry rebuilt: added %v, removed %v\n", diff.Added, diff.Removed)
	}

	_ = l.events.Emit(LoopEventRegistryRebuilt, RegistryRebuiltPayload{
		Added:   diff.Added,
		Removed: diff.Removed,
	})

	l.auditOrders()
}

// Shutdown leaves the stages' and agents' sessions running, detached, for
// the next loop to reattach to, and stops the sessions that cannot run on
// without it. Called during process exit.
func (l *Loop) Shutdown() {
	l.shutdownOnce.Do(func() {
		if l.detaching != nil {
			close(l.detaching)
		}
		activeSessions := l.detachSessions()
		adoptedSessions := l.adoptedSessionIDsSnapshot()

		l.terminateActiveSessions(activeSessions)
		l.terminateAdoptedSessions(adoptedSessions)
		if l.waitForActiveSessionExit(shutdownDeadline, activeSessions) {
			return
		}

		l.logger.Warn("shutdown terminate deadline exceeded; escalating to force kill",
			"timeout", shutdownDeadline,
			"active_sessions_pending", countPendingDone(activeSessions),
		)

		l.forceKillActiveSessions(activeSessions)
		l.forceKillAdoptedSessions(adoptedSessions)
		if l.waitForActiveSessionExit(shutdownDeadline, activeSessions) {
			return
		}

		l.logger.Warn("shutdown force kill deadline exceeded",
			"timeout", shutdownDeadline,
			"active_sessions_pending", countPendingDone(activeSessions),
		)
	})
}

func (l *Loop) adoptedSessionIDsSnapshot() []string {
	sessionIDs := make([]string, 0, len(l.cooks.adoptedSessions))
	for _, sessionID := range l.cooks.adoptedSessions {
		id := strings.TrimSpace(sessionID)
		if id == "" {
			continue
		}
		sessionIDs = append(sessionIDs, id)
	}
	return sessionIDs
}

func (l *Loop) terminateActiveSessions(sessions []loopruntime.SessionHandle) {
	for _, session := range sessions {
		if err := session.Terminate(); err != nil {
			l.logger.Warn("shutdown terminate session failed", "session", session.ID(), "error", err)
		}
	}
}

func (l *Loop) forceKillActiveSessions(sessions []loopruntime.SessionHandle) {
	for _, session := range sessions {
		if err := session.ForceKill(); err != nil {
			l.logger.Warn("shutdown force kill session failed", "session", session.ID(), "error", err)
		}
	}
}

func (l *Loop) terminateAdoptedSessions(sessionIDs []string) {
	for _, sessionID := range sessionIDs {
		monitor.TerminateSession(l.runtimeDir, sessionID)
	}
}

func (l *Loop) forceKillAdoptedSessions(sessionIDs []string) {
	for _, sessionID := range sessionIDs {
		monitor.ForceKillSession(l.runtimeDir, sessionID)
	}
}

func (l *Loop) waitForActiveSessionExit(timeout time.Duration, sessions []loopruntime.SessionHandle) bool {
	if len(sessions) == 0 {
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var wg sync.WaitGroup
	for _, session := range sessions {
		doneCh := session.Done()
		wg.Add(1)
		go func(done <-chan struct{}) {
			defer wg.Done()
			select {
			case <-done:
			case <-ctx.Done():
			}
		}(doneCh)
	}

	wait := make(chan struct{})
	go func() {
		defer close(wait)
		wg.Wait()
	}()

	select {
	case <-wait:
		return ctx.Err() == nil
	case <-ctx.Done():
		<-wait
		return false
	}
}

func countPendingDone(sessions []loopruntime.SessionHandle) int {
	pending := 0
	for _, session := range sessions {
		select {
		case <-session.Done():
		default:
			pending++
		}
	}
	return pending
}

func (l *Loop) Run(ctx context.Context) error {
	if strings.TrimSpace(l.projectDir) == "" {
		return fmt.Errorf("project directory not set")
	}
	if err := os.MkdirAll(l.runtimeDir, 0o755); err != nil {
		return fmt.Errorf("create runtime directory: %w", err)
	}
	// Removing a done order's build output can take minutes.
	l.cleanups.async = true
	if err := l.startup(ctx); err != nil {
		return err
	}
	if err := l.Cycle(ctx); err != nil {
		return err
	}

	// Watch skill paths for hot-reload.
	skillWatcher, skillWatchErr := skill.NewSkillWatcher(l.config.Skills.Paths, func() {
		l.registryStale.Store(true)
	})
	if skillWatchErr != nil {
		fmt.Fprintf(os.Stderr, "skill.watcher: %v\n", skillWatchErr)
	} else {
		go skillWatcher.Run(ctx)
		defer skillWatcher.Close()
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer watcher.Close()
	if err := watcher.Add(l.runtimeDir); err != nil {
		return fmt.Errorf("watch runtime directory: %w", err)
	}

	ticker := time.NewTicker(l.pollInterval())
	defer ticker.Stop()
	cycleTrigger := make(chan struct{}, 1)
	l.setEffectWake(cycleTrigger)
	l.agents.wake = cycleTrigger
	// Agent sessions reattached at startup started before the wake was set.
	for _, handle := range l.agents.handles {
		l.wakeWhenDone(handle.session)
	}
	l.external.start(ctx, cycleTrigger)
	watchErr := make(chan error, 1)
	go l.forwardRuntimeWatcher(ctx, watcher.Events, watcher.Errors, cycleTrigger, watchErr)

	for {
		select {
		case <-ctx.Done():
			l.shutdownAndDrain()
			return nil
		case <-ticker.C:
			enqueueRuntimeCycle(cycleTrigger)
		case <-cycleTrigger:
			if err := l.runOnce(ctx); err != nil {
				return err
			}
		case err := <-watchErr:
			if err != nil {
				return err
			}
		}
	}
}

// startup brings the loop in step with what happened while no loop ran:
// canonical state, the sessions that outlived the last loop, and tracker
// and GitHub changes, before the first cycle dispatches anything.
func (l *Loop) startup(ctx context.Context) error {
	if err := l.loadOrBootstrapCanonical(); err != nil {
		return err
	}
	if err := l.reconcile(ctx); err != nil {
		return err
	}
	if err := l.hydrateProcessedCommands(); err != nil {
		return err
	}
	if err := l.replanLostRebases(); err != nil {
		return err
	}
	return l.syncExternalNow(ctx)
}

func (l *Loop) runOnce(ctx context.Context) error {
	if err := l.Cycle(ctx); err != nil {
		return err
	}
	if l.state != StateDraining || l.watcherCount.Load() != 0 {
		return nil
	}
	return l.drainCompletions(context.Background())
}

func (l *Loop) forwardRuntimeWatcher(
	ctx context.Context,
	events <-chan fsnotify.Event,
	errors <-chan error,
	cycleTrigger chan<- struct{},
	watchErr chan<- error,
) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if shouldTriggerRuntimeCycle(ev.Name) {
				enqueueRuntimeCycle(cycleTrigger)
			}
		case err, ok := <-errors:
			if !ok {
				return
			}
			if err == nil {
				continue
			}
			select {
			case watchErr <- fmt.Errorf("watch runtime directory: %w", err):
			default:
			}
			return
		}
	}
}

func enqueueRuntimeCycle(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func shouldTriggerRuntimeCycle(path string) bool {
	switch filepath.Base(path) {
	case "orders.json", "orders-next.json", "control.ndjson":
		return true
	default:
		return false
	}
}

func (l *Loop) Cycle(ctx context.Context) error {
	if l.registryStale.Load() {
		l.rebuildRegistry()
		l.registryStale.Store(false)
	}
	if !l.canonicalLoaded {
		if err := l.loadOrBootstrapCanonical(); err != nil {
			return l.classifySystemHard(
				"cycle.load_canonical",
				formatCycleFailureMessage("cycle.load_canonical", "load canonical state"),
				err,
			)
		}
	}

	// Snapshot capacity before control commands can mutate it.
	cycleCapacity := l.config.Concurrency.MaxConcurrency

	ready, err := l.runCycleMaintenance(ctx)
	if err != nil {
		return l.classifySystemHard(
			"cycle.maintenance",
			formatCycleFailureMessage("cycle.maintenance", "maintenance"),
			err,
		)
	}
	if !ready {
		if err := l.stampStatus(); err != nil {
			return l.classifySystemHard(
				"persist.status_stamp",
				formatCycleFailureMessage("persist.status_stamp", "stamp status"),
				err,
			)
		}
		return nil
	}

	l.lastMiseWarnings = nil
	brief, warnings, running, miseChanged, err := l.buildCycleBrief(ctx)
	if err != nil {
		return l.classifySystemHard(
			"build.brief",
			formatCycleFailureMessage("build.brief", "build cycle brief"),
			err,
		)
	}
	l.lastMiseWarnings = warnings
	if !running {
		if err := l.stampStatus(); err != nil {
			return l.classifySystemHard(
				"persist.status_stamp",
				formatCycleFailureMessage("persist.status_stamp", "stamp status"),
				err,
			)
		}
		return nil
	}

	_, shouldContinue, err := l.prepareOrdersForCycle(brief, miseChanged)
	if err != nil {
		return l.classifySystemHard(
			"build.prepare_orders",
			formatCycleFailureMessage("build.prepare_orders", "prepare orders"),
			err,
		)
	}
	if !shouldContinue {
		if err := l.stampStatus(); err != nil {
			return l.classifySystemHard(
				"persist.status_stamp",
				formatCycleFailureMessage("persist.status_stamp", "stamp status"),
				err,
			)
		}
		return nil
	}

	candidates, err := l.planCycleSpawns(brief, cycleCapacity)
	if err != nil {
		return l.classifySystemHard(
			"cycle.plan_dispatch",
			formatCycleFailureMessage("cycle.plan_dispatch", "plan dispatch"),
			err,
		)
	}
	if err := l.spawnPlannedCandidates(ctx, candidates); err != nil {
		return l.classifySystemHard(
			"cycle.spawn",
			formatCycleFailureMessage("cycle.spawn", "spawn cooks"),
			err,
		)
	}
	// Flush all in-memory state to disk at cycle end.
	if err := l.flushState(); err != nil {
		return l.classifySystemHard(
			"persist.flush_state",
			formatCycleFailureMessage("persist.flush_state", "flush state"),
			err,
		)
	}
	l.publishState()
	if err := l.stampStatus(); err != nil {
		return l.classifySystemHard(
			"persist.status_stamp",
			formatCycleFailureMessage("persist.status_stamp", "stamp status"),
			err,
		)
	}
	return nil
}

func (l *Loop) runCycleMaintenance(ctx context.Context) (bool, error) {
	if l.registryErr != nil {
		l.registryFailCount++
		if l.registryFailCount >= 3 {
			return false, l.registryErr
		}
		fmt.Fprintf(os.Stderr, "skill registry error (attempt %d/3, skipping cycle): %v\n", l.registryFailCount, l.registryErr)
		return false, nil
	}
	l.runMonitorPass(ctx)
	if err := l.enqueueTerminalActiveCompletions(ctx); err != nil {
		return false, err
	}
	if err := l.drainCompletions(ctx); err != nil {
		return false, err
	}
	if err := l.processControlCommands(); err != nil {
		return false, err
	}
	if err := l.drainCompletions(ctx); err != nil {
		return false, err
	}
	if err := l.drainExternalObservations(); err != nil {
		return false, err
	}
	if err := l.drainEffects(ctx); err != nil {
		return false, err
	}
	l.endFinishedReviewDrivers()
	if err := l.failIdleHeldWriters(ctx); err != nil {
		return false, err
	}
	if err := l.runAgents(ctx); err != nil {
		return false, err
	}
	// An agent that just ended may free a stage held for it.
	if err := l.releaseHeldCompletions(ctx); err != nil {
		return false, err
	}
	if err := l.runSimulators(ctx); err != nil {
		return false, err
	}
	l.cleanUpDoneOrders(ctx)
	if err := l.reconcileOrphanedStages(); err != nil {
		return false, err
	}
	l.publishExternalTargets()
	return true, nil
}

func (l *Loop) shutdownAndDrain() {
	l.Shutdown()

	done := make(chan struct{})
	go func() {
		l.watcherWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		// All watchers quiesced normally.
	case <-time.After(shutdownDeadline + time.Second):
		l.logger.Warn("shutdown timeout exceeded, killing leaked sessions",
			"timeout", shutdownDeadline+time.Second,
			"leaked_watchers", l.watcherCount.Load(),
		)
		for orderID, cook := range l.cooks.activeCooksByOrder {
			if err := cook.session.ForceKill(); err != nil {
				l.logger.Warn("force kill leaked session failed", "order_id", orderID, "session_id", cook.session.ID(), "error", err)
			}
			l.logger.Warn("cancelled leaked session", "order_id", orderID, "session_id", cook.session.ID())
		}
	}

	l.waitForEffects(shutdownDeadline)
	l.waitForOrderCleanups(shutdownDeadline)
	l.external.wait(externalStopTimeout)
	_ = l.drainCompletions(context.Background())
}

// emitEvent creates a StateEvent and applies it to the canonical state via the
// reducer. Effects are recorded in the ledger; legacy kinds are deferred
// because the loop performs them imperatively, and the effect executor
// (drainEffects) runs the rest.
func (l *Loop) emitEvent(eventType ingest.EventType, payload any) {
	if err := l.emitEventChecked(eventType, payload); err != nil {
		l.logger.Warn("canonical event apply failed", "type", string(eventType), "error", err)
	}
}

func (l *Loop) emitEventChecked(eventType ingest.EventType, payload any) error {
	// Reducing onto unloaded canonical state would persist an empty snapshot,
	// which the next loadOrBootstrapCanonical then trusts over the legacy
	// files. Load or bootstrap first; the load also restores eventCounter.
	if err := l.ensureCanonicalLoaded(); err != nil {
		return fmt.Errorf("load canonical state before %s: %w", eventType, err)
	}
	id := l.eventCounter.Add(1)
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("canonical event payload encoding failed: %w", err)
	}
	evt := ingest.StateEvent{
		ID:        ingest.EventID(id),
		Source:    string(ingest.SourceInternal),
		Type:      string(eventType),
		Timestamp: l.deps.Now(),
		Payload:   json.RawMessage(raw),
	}
	next, effects, err := reducer.Reduce(l.canonical, evt)
	if err != nil {
		return fmt.Errorf("canonical reducer failed: %w", err)
	}
	if l.effectLedger == nil {
		l.effectLedger = reducer.NewEffectLedger()
	}
	if err := reducer.ApplyLedgerEvent(l.effectLedger, evt); err != nil {
		return fmt.Errorf("canonical effect ledger update failed: %w", err)
	}
	l.canonical = next
	for _, effect := range effects {
		l.effectLedger.Record(effect)
	}
	if err := l.persistCanonicalCheckpoint(); err != nil {
		return fmt.Errorf("canonical checkpoint persistence failed: %w", err)
	}
	if len(effects) > 0 {
		l.logger.Debug("canonical effects emitted", "type", string(eventType), "count", len(effects))
	}
	return nil
}
