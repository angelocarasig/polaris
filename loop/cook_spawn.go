package loop

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/stringx"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/worktree"
)

// ensureSkillFresh verifies the skill is resolvable via the registry.
// If not found, it rebuilds the registry once and retries.
// Returns true if the skill exists after potential rebuild.
func (l *Loop) ensureSkillFresh(skillName string) bool {
	if _, ok := l.registry.ByKey(skillName); ok {
		return true
	}
	l.rebuildRegistry()
	_, ok := l.registry.ByKey(skillName)
	return ok
}

type spawnOptions struct {
	attempt     int
	resume      string
	displayName string // preserved across retries; empty = compute from session ID
}

// atMaxConcurrency reports whether max_concurrency tickets are running. The
// scheduler's own session is not a ticket and takes no slot.
func (l *Loop) atMaxConcurrency() bool {
	maxCooks := l.config.Concurrency.MaxConcurrency
	if maxCooks <= 0 {
		maxCooks = 1
	}
	return len(l.cooks.activeCooksByOrder)-l.loopControlCooks()+len(l.cooks.adoptedTargets) >= maxCooks
}

// loopControlCooks is how many running cooks are the loop's own orders
// (the scheduler, its bootstrap), which max_concurrency does not count.
func (l *Loop) loopControlCooks() int {
	n := 0
	for orderID := range l.cooks.activeCooksByOrder {
		if isLoopControlOrder(orderID) {
			n++
		}
	}
	return n
}

func (l *Loop) spawnCook(ctx context.Context, cand dispatchCandidate, order Order, opts spawnOptions) error {
	if isScheduleStage(cand.Stage) {
		return l.spawnSchedule(ctx, order, opts.attempt, opts.resume)
	}

	stage := cand.Stage
	// Stages added by the reducer (revise, land, resolve, cloned proof)
	// carry no routing; they take the defaults when dispatched.
	stage.Provider = nonEmpty(stage.Provider, l.config.Routing.Defaults.Provider)
	stage.Model = nonEmpty(stage.Model, l.config.Routing.Defaults.Model)

	// Belt-and-suspenders: give the registry one last chance to pick up
	// the skill before dispatch, in case fsnotify missed an event.
	if skillName := strings.TrimSpace(stage.Skill); skillName != "" {
		l.ensureSkillFresh(skillName)
	}
	drive := l.isDriveStage(stage)
	if drive {
		if resumed, err := l.resumeReviewDriver(ctx, cand, stage, order, opts); resumed || err != nil {
			return err
		}
	}

	// A loop-control order runs in the main checkout with no worktree, so
	// what it writes reaches the loop at once. Every other order is a
	// delivery order: all its stages share one worktree on the order branch.
	name := orderWorktreeName(cand.OrderID)
	worktreeName, worktreePath, created := "", l.projectDir, false
	resumePrompt := opts.resume
	if !isLoopControlOrder(cand.OrderID) {
		var err error
		worktreeName, created, err = l.prepareOrderWorktree(cand.OrderID, order.Title)
		if err != nil {
			return err
		}
		worktreePath = l.worktreePath(worktreeName)
		if !created && opts.attempt > 0 {
			resetWorktreeState(worktreePath)
			if hint := worktreeResumeContext(worktreePath, worktreeName); hint != "" {
				resumePrompt = stringx.JoinNonEmpty("\n\n", hint, resumePrompt)
			}
		}
	}
	prompt := buildCookPrompt(cand.OrderID, stage, order.Plan, order.Title, order.Rationale, resumePrompt)

	if runtime := stringx.Normalize(stage.Runtime); runtime != "" && runtime != "process" {
		l.logger.Info("delivery order runs on the process runtime",
			"order", cand.OrderID, "stage", cand.StageIndex, "requested_runtime", runtime)
	}
	taskType, _ := l.registry.ByKey(stage.TaskKey)
	req := loopruntime.DispatchRequest{
		Name:                 name,
		Prompt:               prompt,
		Provider:             stage.Provider,
		Model:                stage.Model,
		Skill:                stage.Skill,
		WorktreePath:         worktreePath,
		AllowPrimaryCheckout: worktreeName == "",
		TaskKey:              taskType.Key,
		Runtime:              "process", // orders run only on the process runtime
		DisplayName:          opts.displayName,
		Title:                order.Title,
		RetryCount:           opts.attempt,
		EnvVars:              l.cookSessionEnv(cand, stage),
	}
	if drive {
		model, effort := l.config.Agents.RoleDefaults(driverRole)
		req.Provider, req.Model, req.ReasoningLevel = "claude", model, effort
		// The driver directs agents and writes no source; the enforcement
		// hooks read its role from here.
		req.EnvVars["POLARIS_ROLE"] = driverRole
		req = l.resumedDriverRequest(cand.OrderID, req)
	}
	attemptID := dispatchAttemptID(cand.OrderID, cand.StageIndex, opts.attempt)
	l.emitEvent(ingest.EventDispatchRequested, map[string]any{
		"order_id":    cand.OrderID,
		"stage_index": cand.StageIndex,
		"attempt_id":  attemptID,
	})

	session, fallbackOutcome, err := l.dispatchSession(ctx, req)
	if err != nil {
		return l.handleCookDispatchFailure(cand, stage, worktreeName, created, attemptID, err)
	}
	if err := l.writeProjectionState(); err != nil {
		l.logger.Warn("write projection after dispatch failed",
			"order", cand.OrderID,
			"stage", cand.StageIndex,
			"error", err)
	}

	displayName := strings.TrimSpace(opts.displayName)
	if displayName == "" {
		displayName = stringx.KitchenName(session.ID())
	}

	dispatchedRuntime := stringx.Normalize(req.Runtime)
	if fallbackOutcome.Class == AgentStartFailureClassFallback {
		dispatchedRuntime = stringx.Normalize(fallbackOutcome.SelectedRuntime)
	}
	if dispatchedRuntime == "" {
		dispatchedRuntime = "process"
	}

	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    cand.OrderID,
			stageIndex: cand.StageIndex,
			stage:      stage,
			plan:       order.Plan,
		},
		orderStatus:       order.Status,
		session:           session,
		worktreeName:      worktreeName,
		worktreePath:      req.WorktreePath,
		attempt:           opts.attempt,
		generation:        l.nextDispatchGeneration(),
		displayName:       displayName,
		dispatchedRuntime: dispatchedRuntime,
	}
	l.trackCookStarted(cook)
	l.cooks.activeCooksByOrder[cand.OrderID] = cook
	l.startSessionWatcher(ctx, cook, false)
	if drive {
		l.takeDriverSteer(cand.OrderID, session.ID())
	}

	// Emit V2 canonical state events for dispatch.
	l.emitEvent(ingest.EventDispatchCompleted, map[string]any{
		"order_id":      cand.OrderID,
		"stage_index":   cand.StageIndex,
		"attempt_id":    attemptID,
		"session_id":    session.ID(),
		"worktree_name": worktreeName,
	})

	l.logger.Info("cook dispatched", "order", cand.OrderID, "stage", cand.StageIndex, "session", session.ID(), "worktree", worktreeName, "attempt", opts.attempt)
	return nil
}

func (l *Loop) dispatchSession(ctx context.Context, req loopruntime.DispatchRequest) (loopruntime.SessionHandle, RuntimeFallbackOutcome, error) {
	runtimeName := stringx.Normalize(req.Runtime)
	if runtimeName == "" {
		runtimeName = stringx.Normalize(l.config.Runtime.Default)
	}
	if runtimeName == "" {
		runtimeName = "process"
	}

	runtime := l.deps.Runtimes[runtimeName]
	if runtime == nil {
		notConfigured := newRuntimeNotConfiguredError(runtimeName)
		return nil, RuntimeFallbackOutcome{}, classifyAgentStartFailure(runtimeName, notConfigured)
	}

	req.Runtime = runtimeName
	if err := ensureScratch(req.EnvVars); err != nil {
		return nil, RuntimeFallbackOutcome{}, err
	}
	session, err := runtime.Dispatch(ctx, req)
	if err == nil {
		return session, RuntimeFallbackOutcome{}, nil
	}
	if runtimeName != "process" {
		if fallback := l.deps.Runtimes["process"]; fallback != nil {
			l.logger.Warn("runtime dispatch failed, falling back to process", "runtime", runtimeName, "error", err)
			req.Runtime = "process"
			req.DispatchWarning = fmt.Sprintf("%s dispatch failed: %v", runtimeName, err)
			outcome := newRuntimeFallbackOutcome(
				runtimeName,
				"process",
				"runtime fallback used process dispatcher",
				err,
			)
			fallbackSession, fallbackErr := fallback.Dispatch(ctx, req)
			if fallbackErr != nil {
				return nil, outcome, classifyAgentStartFailure("process", fallbackErr)
			}
			return fallbackSession, outcome, nil
		}
	}
	return nil, RuntimeFallbackOutcome{}, classifyAgentStartFailure(runtimeName, err)
}

func (l *Loop) handleCookDispatchFailure(cand dispatchCandidate, stage Stage, worktreeName string, created bool, attemptID string, err error) error {
	if created {
		_ = l.deps.Worktree.Cleanup(worktreeName, worktree.CleanupOpts{Force: true, KeepBranch: true})
	}
	envelope, ok := asDispatchFailureEnvelope(err)
	if !ok {
		envelope = classifyAgentStartFailure(stage.Runtime, err)
	}

	reason := "dispatch failed: " + envelope.Error()
	if err := l.requireCanonicalOrder(cand.OrderID); err != nil {
		return err
	}
	if err := l.emitOrderEvent(ingest.EventStageFailed, map[string]any{
		"order_id":      cand.OrderID,
		"stage_index":   cand.StageIndex,
		"attempt_id":    attemptID,
		"worktree_name": worktreeName,
		"error":         reason,
	}); err != nil {
		return err
	}
	if err := l.writeProjectionState(); err != nil {
		return err
	}
	cook := &cookHandle{
		cookIdentity: cookIdentity{
			orderID:    cand.OrderID,
			stageIndex: cand.StageIndex,
			stage:      stage,
		},
	}
	l.recordStageFailure(cook, reason, OrderFailureClassStageTerminal, nil)
	l.forwardToScheduler(cook, "dispatch_failed", reason, nil)
	l.classifyOrderHard(
		"cycle.dispatch_terminal",
		OrderFailureClassStageTerminal,
		cand.OrderID,
		cand.StageIndex,
		reason,
		err,
	)
	l.logger.Warn("cook dispatch failed; order marked failed",
		"order", cand.OrderID, "stage", cand.StageIndex, "error", err, "class", envelope.Class)
	return nil
}

// cookSessionEnv returns the environment an agent session needs to call
// polaris from its worktree: the main checkout (so CLI writes land in the
// project's .polaris/, not the worktree's), its own order and stage, and its
// skill's folder (for scripts/). POLARIS_SKILL_DIR is omitted when the skill
// isn't in the registry.
//
// With GitHub delivery on, GH_REPO names the delivery repository. gh honours
// it for pr commands and for {owner}/{repo} in gh api, so an agent's gh calls
// reach the repository Polaris opened the PR in even when the checkout has
// other remotes (an upstream fork parent) that gh would otherwise pick.
func (l *Loop) cookSessionEnv(cand dispatchCandidate, stage Stage) map[string]string {
	env := map[string]string{
		"POLARIS_PROJECT_DIR": l.projectDir,
		"POLARIS_ORDER_ID":    cand.OrderID,
		"POLARIS_STAGE_INDEX": strconv.Itoa(cand.StageIndex),
		"POLARIS_TASK_KEY":    stage.TaskKey,
		scratchEnv:            stageScratchDir(l.runtimeDir, cand.OrderID, cand.StageIndex),
	}
	if skillType, ok := l.registry.ByKey(strings.TrimSpace(stage.Skill)); ok && skillType.SkillPath != "" {
		env["POLARIS_SKILL_DIR"] = skillType.SkillPath
	}
	if l.deps.GitHub != nil {
		if repo := strings.TrimSpace(l.deps.GitHub.Repository()); repo != "" {
			env["GH_REPO"] = repo
		}
	}
	return env
}

func (l *Loop) worktreePath(name string) string {
	return worktree.WorktreePath(l.projectDir, name)
}

// resetWorktreeState discards uncommitted changes in a worktree so the next
// agent starts from a clean working tree. Committed progress on the worktree
// branch is preserved. Errors are logged but not fatal — a dirty worktree is
// better than failing to dispatch.
func resetWorktreeState(worktreePath string) {
	// Reset tracked files to HEAD.
	checkout := exec.Command("git", "-C", worktreePath, "checkout", ".")
	checkout.Stdout, checkout.Stderr = nil, nil
	_ = checkout.Run()

	// Remove untracked files and directories.
	clean := exec.Command("git", "-C", worktreePath, "clean", "-fd")
	clean.Stdout, clean.Stderr = nil, nil
	_ = clean.Run()
}

// prepareOrderWorktree makes sure a delivery order's worktree exists on its
// branch and returns the worktree name, and whether this call created it.
// On the first dispatch it records the branch with order_branch_created.
func (l *Loop) prepareOrderWorktree(orderID, title string) (string, bool, error) {
	name := orderWorktreeName(orderID)
	if err := l.checkWorktreeFree(name); err != nil {
		return "", false, err
	}

	node := l.canonical.Orders[orderID]
	if node.Delivery != nil && node.Delivery.Branch != "" {
		created, err := l.ensureWorktree(name, node.Delivery.Branch)
		if err != nil {
			return "", false, fmt.Errorf("create worktree %s: %w", name, err)
		}
		return name, created, nil
	}

	// First dispatch. A worktree already on disk, or a branch already named
	// like this order's, was left by an earlier order; starting from either
	// would carry its commits into this order. Remove the worktree without
	// force (its branch stays) and pick a free branch name. A worktree with
	// local changes is not ours to discard, so the dispatch fails instead.
	if _, err := os.Stat(l.worktreePath(name)); err == nil {
		l.logger.Warn("removing worktree left by an earlier order", "order", orderID, "worktree", name)
		if err := l.deps.Worktree.RemoveWorktree(name); err != nil {
			return "", false, fmt.Errorf("worktree %s already exists with local changes; remove it or requeue: %w", name, err)
		}
	}
	trackerKey := ""
	if node.Delivery != nil {
		trackerKey = node.Delivery.Tracker.Key
	}
	branch, err := l.freeOrderBranch(orderBranchName(orderID, trackerKey, title))
	if err != nil {
		return "", false, err
	}
	created, err := l.ensureWorktree(name, branch)
	if err != nil {
		return "", false, fmt.Errorf("create worktree %s: %w", name, err)
	}
	if err := l.recordOrderBranch(orderID, name, branch); err != nil {
		// Nothing references the worktree and branch this call created, so
		// drop both, deleting the branch by its exact name.
		if created {
			l.removeWorktreeAndBranch(orderID, name, branch)
		}
		return "", false, err
	}
	return name, created, nil
}

// checkWorktreeFree fails when a running or adopted session uses worktree
// name, so the worktree is neither shared nor treated as stale.
func (l *Loop) checkWorktreeFree(name string) error {
	for _, active := range l.cooks.activeCooksByOrder {
		if active.worktreeName == name {
			return fmt.Errorf("worktree %s already in use by session %s", name, active.session.ID())
		}
	}
	for orderID, sessionID := range l.cooks.adoptedTargets {
		if !isLoopControlOrder(orderID) && orderWorktreeName(orderID) == name {
			return fmt.Errorf("worktree %s already in use by adopted session %s", name, sessionID)
		}
	}
	return nil
}

// orderBranchMaxSuffix bounds the numeric suffixes freeOrderBranch tries.
const orderBranchMaxSuffix = 100

// freeOrderBranch returns base when no local branch has that name, otherwise
// base with the first free numeric suffix (-2, -3, ...), cut to stay within
// orderBranchMaxLen.
func (l *Loop) freeOrderBranch(base string) (string, error) {
	if !l.deps.Worktree.BranchExists(base) {
		return base, nil
	}
	for n := 2; n <= orderBranchMaxSuffix; n++ {
		suffix := "-" + strconv.Itoa(n)
		stem := base
		if len(stem)+len(suffix) > orderBranchMaxLen {
			stem = strings.TrimRight(stem[:orderBranchMaxLen-len(suffix)], "-/")
		}
		if candidate := stem + suffix; !l.deps.Worktree.BranchExists(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no free branch name for %s: suffixes -2 to -%d are taken", base, orderBranchMaxSuffix)
}

// recordOrderBranch emits order_branch_created on an order's first dispatch,
// with the worktree's head as the base the order's commits build on.
func (l *Loop) recordOrderBranch(orderID, worktreeName, branch string) error {
	baseSHA, err := l.deps.Worktree.Head(worktreeName)
	if err != nil {
		return fmt.Errorf("read base of worktree %s: %w", worktreeName, err)
	}
	return l.emitOrderEvent(ingest.EventOrderBranchCreated, reducer.OrderBranchCreatedPayload{
		OrderID: orderID,
		Branch:  branch,
		BaseSHA: baseSHA,
	})
}

func (l *Loop) ensureWorktree(name, branch string) (bool, error) {
	path := l.worktreePath(name)
	info, err := os.Stat(path)
	if err == nil {
		if !info.IsDir() {
			return false, fmt.Errorf("worktree path %s is not a directory", path)
		}
		return false, nil
	}
	if !os.IsNotExist(err) {
		return false, fmt.Errorf("stat worktree path %s: %w", path, err)
	}

	if err := l.deps.Worktree.Create(name, worktree.CreateOpts{Branch: branch}); err != nil {
		if isWorktreeAlreadyExistsError(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func dispatchAttemptID(orderID string, stageIndex, attempt int) string {
	return fmt.Sprintf("%s-%d-attempt-%d", strings.TrimSpace(orderID), stageIndex, attempt)
}
