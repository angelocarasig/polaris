package loop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// TestPromotionKeepsTheScheduledStages keeps each order's stages as the
// scheduler wrote them: an order the scheduler gave a drive stage is a
// drive order, and one with its own pipeline keeps it.
func TestPromotionKeepsTheScheduledStages(t *testing.T) {
	nextPath := filepath.Join(t.TempDir(), "orders-next.json")
	next := `{"orders":[
		{"id":"42","title":"Zoom","rationale":"Adds zoom.","stages":[{"do":"drive"}]},
		{"id":"43","title":"Pan","rationale":"Adds pan.","stages":[{"do":"execute"},{"do":"reflect"}]},
		{"id":"schedule","stages":[{"do":"schedule"}]}
	]}`
	if err := os.WriteFile(nextPath, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := consumeOrdersNext(nextPath, state.State{}, testLoopRegistry(), config.DefaultConfig())
	if err != nil {
		t.Fatalf("consumeOrdersNext: %v", err)
	}
	stages := map[string][]string{}
	for _, incoming := range result.Orders {
		for _, stage := range incoming.Order.Stages {
			stages[incoming.Order.ID] = append(stages[incoming.Order.ID], stage.TaskKey)
		}
	}
	want := map[string][]string{"42": {"drive"}, "43": {"execute", "reflect"}, "schedule": {"schedule"}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v: a drive skill in the registry must not replace a project's own stages", stages, want)
	}
}

// newDriveEnv runs order 42's drive stage, with agents possible on it.
func newDriveEnv(t *testing.T) (orderWorktreeEnv, *mockSession) {
	t.Helper()
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "drive", "drive", "claude", "claude-sonnet-5-5"))
	env.cycle(t)
	for i, call := range env.rt.calls {
		if call.Skill == "drive" {
			return env, env.rt.sessions[i]
		}
	}
	t.Fatal("no drive session dispatched")
	return env, nil
}

// TestDriverRunsOnOpusAtHighEffort runs the driver on the overview's model
// and effort, whatever its stage names.
func TestDriverRunsOnOpusAtHighEffort(t *testing.T) {
	env, _ := newDriveEnv(t)
	for _, call := range env.rt.calls {
		if call.Skill != "drive" {
			continue
		}
		if call.Model != driveModel || call.ReasoningLevel != driveEffort || call.Provider != "claude" {
			t.Fatalf("driver dispatch = model %q effort %q provider %q, want %s %s claude", call.Model, call.ReasoningLevel, call.Provider, driveModel, driveEffort)
		}
	}
}

// TestOrderReadyCompletesTheDriveStage completes the drive stage once the
// driver said the order is ready and its session ended, so the order goes
// to review and its PR is published.
func TestOrderReadyCompletesTheDriveStage(t *testing.T) {
	env, driver := newDriveEnv(t)
	// The driver's agents left commits on the order branch.
	env.wt.dirty = map[string]bool{orderWorktreeName("42"): true}
	if ack := env.control(t, ControlCommand{Action: "order-ready", OrderID: "42"}); ack.Status != "ok" {
		t.Fatalf("order-ready: %s", ack.Message)
	}
	driver.complete("completed")
	env.cycle(t)
	order := env.loop.canonical.Orders["42"]
	if order.Stages[0].Status != state.StageCompleted || order.Status != state.OrderInReview {
		t.Fatalf("stage %q, order %q; want the drive stage completed and the order in review", order.Stages[0].Status, order.Status)
	}
}

// TestDriverEndingWithoutReadyFailsTheStage fails a drive stage whose
// session ended without `polaris order ready`: the order is not done.
func TestDriverEndingWithoutReadyFailsTheStage(t *testing.T) {
	env, driver := newDriveEnv(t)
	driver.complete("completed")
	env.cycle(t)
	stage := env.loop.canonical.Orders["42"].Stages[0]
	if stage.Status == state.StageCompleted {
		t.Fatal("drive stage completed without order ready")
	}
	last := stage.Attempts[len(stage.Attempts)-1]
	if !strings.Contains(last.Error, "polaris order ready") {
		t.Fatalf("last attempt error = %q, want it to name polaris order ready", last.Error)
	}
}

func TestOrderReadyRefusals(t *testing.T) {
	env, _ := newDriveEnv(t)
	for _, cmd := range []ControlCommand{
		{ID: "r1", Action: "order-ready", OrderID: "99"},
		{ID: "r2", Action: "order-ready", OrderID: ""},
	} {
		if ack := env.control(t, cmd); ack.Status != "error" {
			t.Errorf("order-ready for %q accepted", cmd.OrderID)
		}
	}
	plain := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("43", "execute", "execute", "claude", "claude-sonnet-5-5"))
	plain.cycle(t)
	if ack := plain.control(t, ControlCommand{ID: "r3", Action: "order-ready", OrderID: "43"}); ack.Status != "error" || !strings.Contains(ack.Message, "drive") {
		t.Fatalf("order-ready on an order without a running drive stage: %+v", ack)
	}
}

// TestSteerByOrderReachesTheDriver sends a steer aimed at an order to its
// driver session.
func TestSteerByOrderReachesTheDriver(t *testing.T) {
	ctrl := &mockController{steerable: true}
	rt := newMockRuntime()
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		s := &steerableSession{mockSession: &mockSession{id: req.Name + "-id", status: "running", done: make(chan struct{})}, ctrl: ctrl}
		rt.sessions = append(rt.sessions, s.mockSession)
		return s, nil
	}
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), testOrder("42", "drive", "drive", "claude", "claude-sonnet-5-5"))
	env.loop.deps.Runtimes["process"] = rt
	env.cycle(t)

	if ack := env.control(t, ControlCommand{Action: "steer", Target: "42", Prompt: "skip the profiler"}); ack.Status != "ok" {
		t.Fatalf("steer: %s", ack.Message)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ctrl.mu.Lock()
		sent := ctrl.lastSentMessage
		ctrl.mu.Unlock()
		if strings.Contains(sent, "skip the profiler") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("driver never got the steer (last message %q)", sent)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
