package loop

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
)

// driverSessions makes rt dispatch steerable sessions, each with its own ID
// and a controller whose sent messages start a turn, as Claude's do. It
// returns the controllers by session ID.
func driverSessions(rt *mockRuntime) map[string]*mockController {
	ctrls := map[string]*mockController{}
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		ctrl := &mockController{steerable: true, turnOnSend: true}
		id := fmt.Sprintf("%s-%d", req.Name, len(rt.sessions)+1)
		s := &steerableSession{mockSession: &mockSession{id: id, status: "running", done: make(chan struct{})}, ctrl: ctrl}
		rt.sessions = append(rt.sessions, s.mockSession)
		ctrls[id] = ctrl
		return s, nil
	}
	return ctrls
}

// newReviewDriverEnv runs order 42's drive stage in a steerable session,
// with orders as more orders to run.
func newReviewDriverEnv(t *testing.T, cfg config.Config, orders ...Order) (orderWorktreeEnv, map[string]*mockController) {
	t.Helper()
	env := newOrderWorktreeEnv(t, cfg, append([]Order{testOrder("42", "drive", "drive", "claude", "claude-sonnet-5-5")}, orders...)...)
	ctrls := driverSessions(env.rt)
	env.wt.dirty = map[string]bool{orderWorktreeName("42"): true}
	env.cycle(t)
	return env, ctrls
}

// driverOf returns the session of order 42's current or last driver.
func (e orderWorktreeEnv) driverOf(t *testing.T) *mockSession {
	t.Helper()
	var last *mockSession
	for i, call := range e.rt.calls {
		if call.Skill == "drive" {
			last = e.rt.sessions[i]
		}
	}
	if last == nil {
		t.Fatal("no driver dispatched")
	}
	return last
}

// endDriverTurn ends the driver's turn with its session still running, as
// Claude does after `polaris order ready`: its controller is idle and the
// monitor says its session finished.
func (e orderWorktreeEnv) endDriverTurn(t *testing.T, driver *mockSession, ctrl *mockController) {
	t.Helper()
	ctrl.setBusy(false)
	e.writeSessionMeta(t, driver.id, `{"status":"exited"}`)
	e.cycle(t)
}

// parkDriver runs order ready and ends the driver's turn: order 42 goes to
// review with its driver kept open.
func (e orderWorktreeEnv) parkDriver(t *testing.T, ctrls map[string]*mockController) *mockSession {
	t.Helper()
	driver := e.driverOf(t)
	e.orderReady(t)
	e.endDriverTurn(t, driver, ctrls[driver.id])
	order := e.loop.canonical.Orders["42"]
	if order.Status != state.OrderInReview {
		t.Fatalf("order 42 is %s after order ready, want in review", order.Status)
	}
	return driver
}

// TestOrderReadyKeepsTheDriverOpenInReview completes the drive stage and
// sends the order to review when the ready driver's turn ends, but keeps
// its session running, idle, as the order's review driver. It counts
// against no limit.
func TestOrderReadyKeepsTheDriverOpenInReview(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	// Its stage's watcher stops, so a draining loop does not wait on it:
	// only the active cooks' are left.
	deadline := time.Now().Add(2 * time.Second)
	for env.loop.watcherCount.Load() != int64(len(env.loop.cooks.activeCooksByOrder)) {
		if time.Now().After(deadline) {
			t.Fatalf("watchers = %d after parking, want one per active cook (%d)", env.loop.watcherCount.Load(), len(env.loop.cooks.activeCooksByOrder))
		}
		time.Sleep(5 * time.Millisecond)
	}

	order := env.loop.canonical.Orders["42"]
	if order.Stages[0].Status != state.StageCompleted {
		t.Fatalf("drive stage %s, want completed", order.Stages[0].Status)
	}
	if order.Driver == nil || !order.Driver.Open || order.Driver.SessionID != driver.id {
		t.Fatalf("driver = %+v, want %s kept open", order.Driver, driver.id)
	}
	if driver.status != "running" {
		t.Fatalf("driver session is %s, want it still running", driver.status)
	}
	if parked := env.loop.cooks.reviewDrivers["42"]; parked == nil || parked.session.ID() != driver.id {
		t.Fatalf("review driver = %+v, want %s", parked, driver.id)
	}
	if _, active := env.loop.cooks.activeCooksByOrder["42"]; active {
		t.Fatal("order 42 still has an active cook while in review")
	}
	for _, id := range env.loop.monitoredSessionIDs() {
		if id == driver.id {
			t.Fatal("the monitor may stop the review driver")
		}
	}
	env.loop.publishState()
	for _, active := range env.loop.State().ActiveCooks {
		if active.SessionID == driver.id {
			t.Fatal("the review driver shows as an active cook")
		}
	}
}

// TestReviewDriverDoesNotCountTowardConcurrency starts another order while
// order 42's driver waits in review, with room for one cook.
func TestReviewDriverDoesNotCountTowardConcurrency(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Concurrency.MaxConcurrency = 1
	env, ctrls := newReviewDriverEnv(t, cfg, testOrder("43", "execute", "execute", "claude", "claude-opus-5-5"))
	if _, active := env.loop.cooks.activeCooksByOrder["43"]; active {
		t.Fatal("order 43 started beside order 42's driver with room for one cook")
	}
	env.parkDriver(t, ctrls)
	env.cycle(t)
	if _, active := env.loop.cooks.activeCooksByOrder["43"]; !active {
		t.Fatal("order 43 did not start while order 42's driver waits in review")
	}
}

// TestSteerReachesTheDriverInReview delivers a steer aimed at an order in
// review to its open driver session, with its conversation: the order goes
// back to work in a new review round, run by that same session, and
// returns to review when the driver says order ready again.
func TestSteerReachesTheDriverInReview(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	ctrl := ctrls[driver.id]
	dispatches := len(env.rt.calls)

	if ack := env.control(t, ControlCommand{ID: "steer-1", Action: "steer", Target: "42", Prompt: "Rename the label to Zoom"}); ack.Status != "ok" {
		t.Fatalf("steer: %s", ack.Message)
	}
	order := env.loop.canonical.Orders["42"]
	if order.Status != state.OrderActive || order.Delivery.ReviewRound != 1 {
		t.Fatalf("order after the steer = %s round %d, want active in round 1", order.Status, order.Delivery.ReviewRound)
	}
	env.cycle(t)

	if len(env.rt.calls) != dispatches {
		t.Fatalf("the steer started %d new sessions, want it sent to the open driver", len(env.rt.calls)-dispatches)
	}
	cook := env.loop.cooks.activeCooksByOrder["42"]
	if cook == nil || cook.session.ID() != driver.id || cook.stageIndex != 1 {
		t.Fatalf("order 42's cook = %+v, want the open driver on the new drive stage", cook)
	}
	if _, parked := env.loop.cooks.reviewDrivers["42"]; parked {
		t.Fatal("the driver is still parked while it runs the new round")
	}
	if n, sent := ctrl.sent(); n != 1 || !strings.Contains(sent, "Rename the label to Zoom") || !strings.Contains(sent, "round 1") {
		t.Fatalf("driver got %d messages, last %q; want the steer once, naming the round", n, sent)
	}
	order = env.loop.canonical.Orders["42"]
	if order.Driver == nil || order.Driver.Status != state.AgentRunning || order.Driver.Open {
		t.Fatalf("driver after the steer = %+v, want it running the new round", order.Driver)
	}
	stage := order.Stages[1]
	if stage.Status != state.StageRunning || stage.Attempts[len(stage.Attempts)-1].SessionID != driver.id {
		t.Fatalf("new drive stage = %s with attempts %+v, want it running in %s", stage.Status, stage.Attempts, driver.id)
	}

	// The monitor still says the session finished its last turn, but the
	// driver is working on the steer: the stage does not end.
	env.cycle(t)
	if cook := env.loop.cooks.activeCooksByOrder["42"]; cook == nil {
		t.Fatal("the steered round ended before the driver's turn did")
	}
	if driver.status != "running" {
		t.Fatalf("driver session is %s during its new round", driver.status)
	}

	// Order ready again: back to review, the driver open again.
	env.orderReady(t)
	env.endDriverTurn(t, driver, ctrl)
	order = env.loop.canonical.Orders["42"]
	if order.Status != state.OrderInReview || order.Stages[1].Status != state.StageCompleted {
		t.Fatalf("order after the second order ready = %s, stage %s; want in review with the stage completed", order.Status, order.Stages[1].Status)
	}
	if order.Driver == nil || !order.Driver.Open || driver.status != "running" {
		t.Fatalf("driver after the second order ready = %+v (session %s), want it kept open again", order.Driver, driver.status)
	}
}

// TestSteersBeforeTheRoundStartsJoinIt sends a second steer, made before
// the round the first opened has started, with the first.
func TestSteersBeforeTheRoundStartsJoinIt(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	for i, prompt := range []string{"Rename the label to Zoom", "And make it bold"} {
		if ack := env.control(t, ControlCommand{ID: fmt.Sprint("steer-", i), Action: "steer", Target: "42", Prompt: prompt}); ack.Status != "ok" {
			t.Fatalf("steer %q: %s", prompt, ack.Message)
		}
	}
	env.cycle(t)
	n, sent := ctrls[driver.id].sent()
	if n != 1 || !strings.Contains(sent, "Rename the label to Zoom") || !strings.Contains(sent, "And make it bold") {
		t.Fatalf("driver got %d messages, last %q; want both steers in one", n, sent)
	}
	if rounds := env.loop.canonical.Orders["42"].Delivery.ReviewRound; rounds != 1 {
		t.Fatalf("review round %d after two steers, want 1", rounds)
	}
}

// TestDriverEndsWhenTheOrderIsDone ends the review driver, a graceful stop
// first, once its order is done: its issue cancelled, its issue done with
// no PR, or the order closed from review.
func TestDriverEndsWhenTheOrderIsDone(t *testing.T) {
	for name, finish := range map[string]func(t *testing.T, env orderWorktreeEnv){
		"issue cancelled": func(t *testing.T, env orderWorktreeEnv) {
			if err := env.loop.emitOrderEvent(ingest.EventIssueCancelledExternal, reducer.IssueCancelledExternalPayload{OrderID: "42"}); err != nil {
				t.Fatal(err)
			}
			env.cycle(t)
		},
		"issue done": func(t *testing.T, env orderWorktreeEnv) {
			issue := &tracker.Issue{Key: "ALE-42", State: tracker.IssueDone, StateChangedAt: time.Now()}
			if err := env.loop.applyExternalPoll(externalPoll{Observations: []ExternalObservation{{OrderID: "42", Issue: issue, ObservedAt: time.Now()}}}); err != nil {
				t.Fatal(err)
			}
			if status := env.loop.canonical.Orders["42"].Status; status != state.OrderCompleted {
				t.Fatalf("order with its issue done = %s, want completed", status)
			}
		},
		"closed in review": func(t *testing.T, env orderWorktreeEnv) {
			if ack := env.control(t, ControlCommand{ID: "close", Action: "review-close", OrderID: "42"}); ack.Status != "ok" {
				t.Fatalf("review-close: %s", ack.Message)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
			driver := env.parkDriver(t, ctrls)
			env.loop.canonical.Orders["42"].Delivery.Tracker = state.TrackerRef{Provider: "linear", ID: "ALE-42", Key: "ALE-42"}
			finish(t, env)
			if driver.status != "terminated" {
				t.Fatalf("driver session is %s, want it asked to stop", driver.status)
			}
			if _, parked := env.loop.cooks.reviewDrivers["42"]; parked {
				t.Fatal("the ended driver is still kept as the order's review driver")
			}
			if d := env.loop.canonical.Orders["42"].Driver; d == nil || d.Open {
				t.Fatalf("driver = %+v, want it recorded as ended", d)
			}
		})
	}
}

// TestSteerToADoneOrderIsRefused says a done order's driver has ended, and
// starts nothing: no new round, no resumed session.
func TestSteerToADoneOrderIsRefused(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	if err := env.loop.emitOrderEvent(ingest.EventIssueCancelledExternal, reducer.IssueCancelledExternalPayload{OrderID: "42"}); err != nil {
		t.Fatal(err)
	}
	env.cycle(t)
	dispatches := len(env.rt.calls)
	for _, target := range []string{"42", driver.id} {
		ack := env.control(t, ControlCommand{ID: "steer-" + target, Action: "steer", Target: target, Prompt: "One more thing"})
		if ack.Status != "error" || ack.Message != "order 42 is done; its driver session has ended" {
			t.Fatalf("steer %s to a done order = %s %q, want it refused as done", target, ack.Status, ack.Message)
		}
	}
	env.cycle(t)
	if len(env.rt.calls) != dispatches || len(env.loop.canonical.Orders["42"].Stages) != 1 {
		t.Fatal("a steer to a done order started work")
	}
}

// TestSteerResumesAnEndedDriverInReview resumes the last driver's Claude
// conversation in a new session with the steer, for an order in review
// whose driver session has ended, as one from before drivers were kept
// open.
func TestSteerResumesAnEndedDriverInReview(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	writeClaudeSession(t, env, driver.id, "claude-uuid-driver")
	driver.complete("completed")
	env.cycle(t)
	if d := env.loop.canonical.Orders["42"].Driver; d == nil || d.Open {
		t.Fatalf("driver after its session ended = %+v, want it recorded as ended", d)
	}

	if ack := env.control(t, ControlCommand{ID: "steer-1", Action: "steer", Target: "42", Prompt: "Rename the label to Zoom"}); ack.Status != "ok" {
		t.Fatalf("steer: %s", ack.Message)
	}
	env.cycle(t)
	call := env.rt.calls[len(env.rt.calls)-1]
	if call.Skill != "drive" || call.ResumeSessionID != "claude-uuid-driver" {
		t.Fatalf("steer started %s resuming %q, want the driver resuming claude-uuid-driver", call.Skill, call.ResumeSessionID)
	}
	if !strings.Contains(call.Prompt, "Rename the label to Zoom") || !strings.Contains(call.Prompt, "polaris order ready") {
		t.Fatalf("resumed driver's prompt = %q, want the steer and what to do with it", call.Prompt)
	}
	cook := env.loop.cooks.activeCooksByOrder["42"]
	if cook == nil || cook.session.ID() == driver.id || cook.stageIndex != 1 {
		t.Fatalf("order 42's cook = %+v, want a new driver session on the new drive stage", cook)
	}
}

// TestRequestChangesOnAHeldOrderSteersTheDriver sends a reviewer's Request
// changes on an order with no PR to comment on to its driver, as a steer.
func TestRequestChangesOnAHeldOrderSteersTheDriver(t *testing.T) {
	env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
	driver := env.parkDriver(t, ctrls)
	if ack := env.control(t, ControlCommand{ID: "rework", Action: "review-rework", OrderID: "42", Prompt: "Zoom past 400% too"}); ack.Status != "ok" {
		t.Fatalf("review-rework on a held order: %s", ack.Message)
	}
	env.cycle(t)
	if cook := env.loop.cooks.activeCooksByOrder["42"]; cook == nil || cook.session.ID() != driver.id {
		t.Fatalf("order 42's cook = %+v, want the open driver", cook)
	}
	if _, sent := ctrls[driver.id].sent(); !strings.Contains(sent, "Zoom past 400% too") {
		t.Fatalf("driver got %q, want the reviewer's comment", sent)
	}
}

// reattachRuntime is a mock runtime that reattaches the sessions it names.
type reattachRuntime struct {
	*mockRuntime
	sessions map[string]loopruntime.SessionHandle
}

func (r *reattachRuntime) Reattach(_ context.Context, sessionID string) (loopruntime.SessionHandle, error) {
	if s, ok := r.sessions[sessionID]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("session %s has no host", sessionID)
}

// TestRestartReattachesTheDriverInReview follows again, after a restart,
// the driver an earlier loop kept open for review, so a steer still reaches
// it; one whose host is gone is recorded as ended.
func TestRestartReattachesTheDriverInReview(t *testing.T) {
	for name, alive := range map[string]bool{"host running": true, "host gone": false} {
		t.Run(name, func(t *testing.T) {
			env, ctrls := newReviewDriverEnv(t, config.DefaultConfig())
			driver := env.parkDriver(t, ctrls)
			next := newOrderWorktreeEnvAt(t, env.loop.projectDir)
			ctrl := &mockController{steerable: true, turnOnSend: true}
			rt := &reattachRuntime{mockRuntime: next.rt, sessions: map[string]loopruntime.SessionHandle{}}
			if alive {
				rt.sessions[driver.id] = &steerableSession{mockSession: &mockSession{id: driver.id, status: "running", done: make(chan struct{})}, ctrl: ctrl}
			}
			next.loop.deps.Runtimes["process"] = rt
			if err := next.loop.startup(context.Background()); err != nil {
				t.Fatalf("startup: %v", err)
			}
			parked, ok := next.loop.cooks.reviewDrivers["42"]
			if !alive {
				if ok {
					t.Fatal("a driver with no host was reattached")
				}
				if d := next.loop.canonical.Orders["42"].Driver; d == nil || d.Open {
					t.Fatalf("driver with no host = %+v, want it recorded as ended", d)
				}
				return
			}
			if !ok || parked.session.ID() != driver.id || parked.worktreeName != orderWorktreeName("42") {
				t.Fatalf("review driver after the restart = %+v, want %s in the order worktree", parked, driver.id)
			}
			if ack := next.control(t, ControlCommand{ID: "steer-after-restart", Action: "steer", Target: driver.id, Prompt: "Keep going"}); ack.Status != "ok" {
				t.Fatalf("steer after the restart: %s", ack.Message)
			}
			next.cycle(t)
			if cook := next.loop.cooks.activeCooksByOrder["42"]; cook == nil || cook.session.ID() != driver.id {
				t.Fatalf("order 42's cook = %+v, want the reattached driver", cook)
			}
			if _, sent := ctrl.sent(); !strings.Contains(sent, "Keep going") {
				t.Fatalf("reattached driver got %q, want the steer", sent)
			}
		})
	}
}
