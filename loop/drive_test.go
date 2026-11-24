package loop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// TestPromotionKeepsTheScheduledStages keeps each order's stages as the
// scheduler wrote them: an order the scheduler gave a drive stage is a
// drive order, and one with its own pipeline keeps it.
func TestPromotionKeepsTheScheduledStages(t *testing.T) {
	nextPath := filepath.Join(t.TempDir(), "orders-next.json")
	next := `{"orders":[
		{"id":"42","title":"Zoom","rationale":"Adds zoom.","stages":[{"do":"drive","prompt":"Add pinch zoom.","extra_prompt":"Phase 2 depends on the gesture API."}]},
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
			if incoming.Order.ID == "42" && (stage.Prompt != "Add pinch zoom." || stage.ExtraPrompt != "Phase 2 depends on the gesture API.") {
				t.Fatalf("drive stage prompt %q, extra_prompt %q; want the scheduler's", stage.Prompt, stage.ExtraPrompt)
			}
		}
	}
	want := map[string][]string{"42": {"drive"}, "43": {"execute", "reflect"}, "schedule": {"schedule"}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v: a drive skill in the registry must not replace a project's own stages", stages, want)
	}
}

// TestPromotionRejectsADriveStageMixedWithOthers refuses an order whose
// stages include a drive stage and anything else, since the driver owns the
// whole order.
func TestPromotionRejectsADriveStageMixedWithOthers(t *testing.T) {
	for name, stages := range map[string]string{
		"drive and reflect": `[{"do":"drive"},{"do":"reflect"}]`,
		"two drive stages":  `[{"do":"drive"},{"do":"drive"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			nextPath := filepath.Join(t.TempDir(), "orders-next.json")
			next := `{"orders":[{"id":"42","title":"Zoom","rationale":"Adds zoom.","stages":` + stages + `}]}`
			if err := os.WriteFile(nextPath, []byte(next), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := consumeOrdersNext(nextPath, state.State{}, testLoopRegistry(), config.DefaultConfig())
			if err == nil || !strings.Contains(err.Error(), `order "42": a drive stage must be the order's only stage`) {
				t.Fatalf("consumeOrdersNext = %v, want the mix refused", err)
			}
		})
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
	order := testOrder("42", "drive", "drive", "claude", "claude-sonnet-5-5")
	order.Stages[0].ExtraPrompt = "Phase 2 depends on the gesture API."
	env := newOrderWorktreeEnv(t, config.DefaultConfig(), order)
	env.cycle(t)
	dispatched := false
	for _, call := range env.rt.calls {
		if call.Skill != "drive" {
			continue
		}
		dispatched = true
		if call.Model != "claude-opus-5-5" || call.ReasoningLevel != "medium" || call.Provider != "claude" {
			t.Fatalf("driver dispatch = model %q effort %q provider %q, want the driver role's claude-opus-5-5 medium on claude", call.Model, call.ReasoningLevel, call.Provider)
		}
		if !strings.Contains(call.Prompt, "Phase 2 depends on the gesture API.") {
			t.Fatalf("driver prompt = %q, want the scheduler's extra_prompt in it", call.Prompt)
		}
		// The enforcement hooks treat the driver as a role that writes no
		// source.
		if call.EnvVars["POLARIS_ROLE"] != "driver" {
			t.Fatalf("driver env POLARIS_ROLE = %q, want driver", call.EnvVars["POLARIS_ROLE"])
		}
		scratch := call.EnvVars["POLARIS_SCRATCH"]
		if scratch != stageScratchDir(env.loop.runtimeDir, "42", 0) {
			t.Fatalf("driver env POLARIS_SCRATCH = %q, want the stage's scratch directory", scratch)
		}
		if info, err := os.Stat(scratch); err != nil || !info.IsDir() {
			t.Fatalf("driver scratch %s does not exist before the session: %v", scratch, err)
		}
	}
	if !dispatched {
		t.Fatal("no driver dispatched")
	}
}

// TestOrderReadyCompletesTheDriveStage completes the drive stage once the
// driver said the order is ready and its session ended, so the order goes
// to review and its PR is published.
func TestOrderReadyCompletesTheDriveStage(t *testing.T) {
	env, driver := newDriveEnv(t)
	// The driver's agents left commits on the order branch.
	env.wt.dirty = map[string]bool{orderWorktreeName("42"): true}
	env.orderReady(t)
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

// registerProof records a proof item of order 42 made at at, as an agent's
// polaris proof add does.
func (e orderWorktreeEnv) registerProof(t *testing.T, at time.Time) {
	t.Helper()
	e.writeProof(t, proof.ProofItem{ID: "p1", Kind: proof.KindScreenshot, Title: "Zoomed", SHA: "x", CreatedAt: at})
}

// writeProof makes items order 42's proof manifest.
func (e orderWorktreeEnv) writeProof(t *testing.T, items ...proof.ProofItem) {
	t.Helper()
	dir, err := paths.New(e.loop.projectDir).ProofState("42")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(proof.Manifest{OrderID: "42", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, proof.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// orderReady registers fresh proof and runs polaris order ready for order
// 42, which must be accepted.
func (e orderWorktreeEnv) orderReady(t *testing.T) {
	t.Helper()
	e.registerProof(t, time.Now())
	if ack := e.control(t, ControlCommand{ID: "ready", Action: "order-ready", OrderID: "42"}); ack.Status != "ok" {
		t.Fatalf("order-ready: %s", ack.Message)
	}
}

// TestOrderReadyRefusesStaleTestResults refuses an order whose latest test
// results are not current at the order branch's head, as when the
// chronicler committed a check after the tester ran: the driver runs the
// tester again. An earlier tests item a later one replaced does not count.
func TestOrderReadyRefusesStaleTestResults(t *testing.T) {
	env, _ := newDriveEnv(t)
	now := time.Now()
	env.writeProof(t,
		proof.ProofItem{ID: "p1", Kind: proof.KindTests, Title: "Tests: 3 passed", Stage: "test", SHA: "x", CreatedAt: now},
		proof.ProofItem{ID: "p2", Kind: proof.KindScreenshot, Title: "Zoomed", Stage: "pilot", SHA: "x", CreatedAt: now},
	)
	ack := env.control(t, ControlCommand{ID: "ready-stale", Action: "order-ready", OrderID: "42"})
	if ack.Status != "error" || !strings.Contains(ack.Message, "test results") || !strings.Contains(ack.Message, "run the tester again") {
		t.Fatalf("order ready with stale test results = %s %q, want it refused", ack.Status, ack.Message)
	}
}

// TestOrderReadyRefusesUnfinishedWork turns the driver's finish checklist
// into code: order ready is refused while an agent is live, while a
// sub-branch holds commits the order branch lacks, and while the order has
// no proof registered since this drive stage began.
func TestOrderReadyRefusesUnfinishedWork(t *testing.T) {
	env, _ := newDriveEnv(t)
	n := 0
	ready := func() ControlAck {
		n++
		return env.control(t, ControlCommand{ID: fmt.Sprintf("ready-%d", n), Action: "order-ready", OrderID: "42"})
	}
	refused := func(why string, wants ...string) {
		t.Helper()
		ack := ready()
		if ack.Status != "error" {
			t.Fatalf("%s: order ready accepted", why)
		}
		for _, want := range wants {
			if !strings.Contains(ack.Message, want) {
				t.Fatalf("%s: refusal %q, want it to contain %q", why, ack.Message, want)
			}
		}
	}

	env.spawn(t, "a", "sub")
	env.cycle(t)
	refused("live agent", "a (student, running)", "live")

	name := orderWorktreeName("42") + "--a"
	env.wt.commits = map[string][]string{name: {"feat: zoom"}}
	_, session := env.agentCall(t, "a")
	env.report(t, "a")
	session.complete("completed")
	env.cycle(t)
	refused("unmerged sub-branch", "a", "not merged", "polaris agent merge a")

	env.wt.merged = map[string]bool{name + "-sha-1": true}
	refused("no proof", "no proof")
	env.registerProof(t, time.Now().Add(-time.Hour))
	refused("only an earlier round's proof", "no proof")

	env.registerProof(t, time.Now())
	if ack := ready(); ack.Status != "ok" {
		t.Fatalf("order ready with everything finished: %s", ack.Message)
	}
}

// TestDriverEndingWithLiveAgentsFailsTheStage does not complete a drive
// stage whose driver said ready while an agent is somehow still live: the
// order is not done, and the failure names the agents.
func TestDriverEndingWithLiveAgentsFailsTheStage(t *testing.T) {
	env, driver := newDriveEnv(t)
	env.spawn(t, "a", "sub")
	env.cycle(t)
	// Recorded directly: order ready itself refuses while an agent is live.
	if err := env.loop.emitOrderEvent(ingest.EventDriverReady, reducer.DriverReadyPayload{OrderID: "42", SessionID: driver.id}); err != nil {
		t.Fatal(err)
	}
	driver.complete("completed")
	env.cycle(t)
	stage := env.loop.canonical.Orders["42"].Stages[0]
	if stage.Status == state.StageCompleted {
		t.Fatal("drive stage completed with a live agent")
	}
	last := stage.Attempts[len(stage.Attempts)-1]
	if !strings.Contains(last.Error, "live agents") || !strings.Contains(last.Error, "a (student, running)") {
		t.Fatalf("last attempt error = %q, want the live agents named", last.Error)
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
