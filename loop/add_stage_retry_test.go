package loop

import (
	"slices"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
)

// failedDeliveryOrderEnv runs order 42 (execute, review, reflect) until its
// review stage fails at commit time, as ALE-9's verify-ios did.
func failedDeliveryOrderEnv(t *testing.T) orderWorktreeEnv {
	t.Helper()
	order := testOrder("42", "execute", "execute", "claude", "claude-opus-5-5")
	order.Stages = append(order.Stages,
		Stage{TaskKey: "review", Skill: "review", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
		Stage{TaskKey: "reflect", Skill: "reflect", Provider: "claude", Model: "claude-opus-5-5", Status: StageStatusPending},
	)
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)
	env.wt.dirty = map[string]bool{"42": true}

	env.cycle(t)
	env.rt.sessions[len(env.rt.sessions)-1].complete("completed")
	env.cycle(t)
	env.wt.commitErr = errCommitIgnoredPath
	env.rt.sessions[len(env.rt.sessions)-1].complete("completed")
	env.cycle(t)
	env.wt.commitErr = nil

	if got := env.loop.canonical.Orders["42"].Status; got != state.OrderFailed {
		t.Fatalf("order status = %q, want failed", got)
	}
	return env
}

var errCommitIgnoredPath = commitIgnoredPathError{}

type commitIgnoredPathError struct{}

func (commitIgnoredPathError) Error() string {
	return "stage changes in worktree: The following paths are ignored by one of your .gitignore files: .polaris"
}

// assertEveryBusyStageHasCook fails when a dispatching or running stage has
// no live cook dispatched for that stage index.
func assertEveryBusyStageHasCook(t *testing.T, l *Loop, orderID string) {
	t.Helper()
	order := l.canonical.Orders[orderID]
	for i, stage := range order.Stages {
		if stage.Status != state.StageRunning && stage.Status != state.StageDispatching {
			continue
		}
		cook, ok := l.cooks.activeCooksByOrder[orderID]
		if !ok || cook.stageIndex != i {
			t.Fatalf("stage %d (%s) is %s with no cook dispatched for it (stages %v)", i, stage.TaskKey, stage.Status, canonicalStageKeys(order))
		}
		if cook.stage.TaskKey != stage.TaskKey {
			t.Fatalf("stage %d is %s but its cook runs %s", i, stage.TaskKey, cook.stage.TaskKey)
		}
	}
}

func canonicalStageKeys(order state.OrderNode) []string {
	keys := make([]string, 0, len(order.Stages))
	for _, stage := range order.Stages {
		keys = append(keys, stage.TaskKey+":"+string(stage.Status))
	}
	return keys
}

// TestAddStageWhileAddedStageRunsKeepsDispatchedIndex reproduces ALE-9: the
// scheduler recovered a failed order with add-stage execute, then added a
// second stage while that execute ran. The second insert landed in front of
// the running stage, so the execute session completed the new stage's index
// and the execute stage stayed running with no session.
func TestAddStageWhileAddedStageRunsKeepsDispatchedIndex(t *testing.T) {
	env := failedDeliveryOrderEnv(t)

	if err := env.loop.controlAddStage(ControlCommand{
		Action: "add-stage", OrderID: "42", TaskKey: "execute",
		Provider: "claude", Model: "claude-sonnet-5-5",
		ExtraPrompt: "Un-ignore .polaris in the root .gitignore.",
	}); err != nil {
		t.Fatalf("add-stage execute: %v", err)
	}
	env.cycle(t)

	calls := env.stageCalls()
	fix := calls[len(calls)-1]
	if fix.Skill != "execute" {
		t.Fatalf("added stage dispatched with skill %q, want execute", fix.Skill)
	}
	if !containsAll(fix.Prompt, "Use Skill(execute)", "Un-ignore .polaris in the root .gitignore.") {
		t.Fatalf("added stage prompt lost its skill or extra_prompt:\n%s", fix.Prompt)
	}
	cook := env.loop.cooks.activeCooksByOrder["42"]
	if cook == nil || cook.stageIndex != 2 {
		t.Fatalf("cook = %+v, want the added execute at stage 2", cook)
	}

	// The second add-stage arrives while the added execute still runs.
	if err := env.loop.controlAddStage(ControlCommand{
		Action: "add-stage", OrderID: "42", TaskKey: "review",
		Provider: "claude", Model: "claude-opus-5-5",
	}); err != nil {
		t.Fatalf("add-stage review: %v", err)
	}
	order := env.loop.canonical.Orders["42"]
	if got, want := canonicalStageKeys(order), []string{
		"execute:completed", "review:failed", "execute:running", "review:pending", "reflect:pending",
	}; !slices.Equal(got, want) {
		t.Fatalf("stages after second add-stage = %v, want %v", got, want)
	}
	assertEveryBusyStageHasCook(t, env.loop, "42")

	env.rt.sessions[len(env.rt.sessions)-1].complete("completed")
	env.cycle(t)

	order = env.loop.canonical.Orders["42"]
	if got := order.Stages[2]; got.TaskKey != "execute" || got.Status != state.StageCompleted {
		t.Fatalf("stage 2 = %s:%s, want the execute the session ran completed (stages %v)", got.TaskKey, got.Status, canonicalStageKeys(order))
	}
	if got := order.Stages[3]; got.TaskKey != "review" || len(got.Attempts) == 0 {
		t.Fatalf("stage 3 = %s:%s with %d attempts, want the re-run review dispatched", got.TaskKey, got.Status, len(got.Attempts))
	}
	assertEveryBusyStageHasCook(t, env.loop, "42")
}

// TestCycleResetsRunningStageWithNoSession checks the safety net: a stage the
// loop holds no cook for is reset and dispatched again, not left running.
func TestCycleResetsRunningStageWithNoSession(t *testing.T) {
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "execute", "execute", "claude", "claude-opus-5-5"))
	env.cycle(t)
	if got := env.loop.canonical.Orders["42"].Stages[0].Status; got != state.StageRunning {
		t.Fatalf("stage 0 = %q, want running", got)
	}

	// The loop loses the cook, as ALE-9's stage 3 lost its session.
	delete(env.loop.cooks.activeCooksByOrder, "42")
	env.cycle(t)

	// The reset records why on the attempt; the re-dispatch reuses its ID.
	stage := env.loop.canonical.Orders["42"].Stages[0]
	if len(stage.Attempts) == 0 || stage.Attempts[0].Error != orphanedStageReason {
		t.Fatalf("attempts = %+v, want the orphaned attempt reset with %q", stage.Attempts, orphanedStageReason)
	}
	if got := len(env.stageCalls()); got != 2 {
		t.Fatalf("stage dispatches = %d, want the reset stage dispatched again", got)
	}
	assertEveryBusyStageHasCook(t, env.loop, "42")
}

func containsAll(s string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}
